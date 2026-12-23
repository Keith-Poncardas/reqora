// Command api runs the Reqora HTTP API server connected to Neon PostgreSQL
// through a least-privilege pooled connection with graceful shutdown support.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auditapi"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/chat"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/invites"
	"reqora/backend/internal/logger"
	"reqora/backend/internal/mailer"
	"reqora/backend/internal/notifications"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/realtime"
	"reqora/backend/internal/requests"
	"reqora/backend/internal/security"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "reqora api fatal: %v\n", err)
		os.Exit(1)
	}
}

// run initializes validated configuration, structured logging, the Neon
// pgxpool connection, authentication services, and the HTTP server until
// interrupted by SIGINT/SIGTERM.
func run() error {
	cfg, err := config.LoadAPI(os.Getenv)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	log, err := logger.New(cfg.LogLevel, os.Stdout)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}

	log.Info("starting reqora api", "config", cfg.SafeSummary())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx, cfg.DB)
	if err != nil {
		log.Error("database pool initialization failed", "error", err.Error())
		return err
	}
	defer pool.Close()

	auditRepo, err := audit.NewPostgresRepository(pool)
	if err != nil {
		return fmt.Errorf("init audit repository: %w", err)
	}
	auditSvc := audit.NewService(auditRepo, log)

	authRepo, err := auth.NewPostgresRepository(pool)
	if err != nil {
		return fmt.Errorf("init auth repository: %w", err)
	}
	oidcClient := auth.NewGoogleOIDCClient(auth.GoogleOIDCConfig{
		ClientID:     cfg.Auth.GoogleClientID,
		ClientSecret: cfg.Auth.GoogleClientSecret,
		RedirectURL:  cfg.Auth.GoogleRedirectURL,
		AuthURL:      cfg.Auth.GoogleAuthURL,
		TokenURL:     cfg.Auth.GoogleTokenURL,
		JWKSURL:      cfg.Auth.GoogleJWKSURL,
	})
	authSvc, err := auth.NewService(auth.ServiceDeps{
		Env:              cfg.Env,
		AuthConfig:       cfg.Auth,
		TrustedProxyHops: cfg.Security.TrustedProxyHops,
		Repo:             authRepo,
		Provider:         oidcClient,
		Audit:            auditSvc,
		Logger:           log,
	})
	if err != nil {
		return fmt.Errorf("init auth service: %w", err)
	}
	authHandler := auth.NewHandler(auth.HandlerDeps{
		Env:              cfg.Env,
		AuthConfig:       cfg.Auth,
		TrustedProxyHops: cfg.Security.TrustedProxyHops,
		Service:          authSvc,
		Audit:            auditSvc,
		Logger:           log,
	})

	var realtimeHub *realtime.Hub

	projectsRepo, err := projects.NewPostgresRepository(pool)
	if err != nil {
		return fmt.Errorf("init projects repository: %w", err)
	}
	projectsSvc, err := projects.NewService(projects.ServiceDeps{
		Repo:   projectsRepo,
		Audit:  auditSvc,
		Logger: log,
		OnMemberRemoved: func(ctx context.Context, projectID, userID uuid.UUID) {
			if realtimeHub != nil {
				realtimeHub.EvictUserFromProject(ctx, projectID, userID)
			}
		},
	})
	if err != nil {
		return fmt.Errorf("init projects service: %w", err)
	}
	projectsHandler := projects.NewHandler(projects.HandlerDeps{
		Env:              cfg.Env,
		TrustedProxyHops: cfg.Security.TrustedProxyHops,
		Service:          projectsSvc,
		Logger:           log,
	})

	turnstileVerifier, err := invites.NewHTTPTurnstileVerifier(invites.HTTPTurnstileConfig{
		SecretKey:        cfg.Turnstile.SecretKey,
		VerifyURL:        cfg.Turnstile.VerifyURL,
		AllowedHostnames: cfg.Turnstile.AllowedHostnames,
	})
	if err != nil {
		return fmt.Errorf("init turnstile verifier: %w", err)
	}
	invitesRepo, err := invites.NewPostgresRepository(pool)
	if err != nil {
		return fmt.Errorf("init invites repository: %w", err)
	}
	invitesSvc, err := invites.NewService(invites.ServiceDeps{
		Repo:             invitesRepo,
		Turnstile:        turnstileVerifier,
		TurnstileSiteKey: cfg.Turnstile.SiteKey,
		Audit:            auditSvc,
		Logger:           log,
	})
	if err != nil {
		return fmt.Errorf("init invites service: %w", err)
	}
	invitesHandler := invites.NewHandler(invites.HandlerDeps{
		Env:              cfg.Env,
		TurnstileConfig:  cfg.Turnstile,
		TrustedProxyHops: cfg.Security.TrustedProxyHops,
		Service:          invitesSvc,
		ProjectsService:  projectsSvc,
		Audit:            auditSvc,
		Logger:           log,
	})

	requestsRepo, err := requests.NewPostgresRepository(pool)
	if err != nil {
		return fmt.Errorf("init requests repository: %w", err)
	}
	requestsSvc, err := requests.NewService(requests.ServiceDeps{
		Repo:   requestsRepo,
		Audit:  auditSvc,
		Logger: log,
	})
	if err != nil {
		return fmt.Errorf("init requests service: %w", err)
	}
	requestsHandler := requests.NewHandler(requests.HandlerDeps{
		Env:              cfg.Env,
		TrustedProxyHops: cfg.Security.TrustedProxyHops,
		Service:          requestsSvc,
		ProjectsService:  projectsSvc,
		Logger:           log,
	})

	chatRepo, err := chat.NewPostgresRepository(pool)
	if err != nil {
		return fmt.Errorf("init chat repository: %w", err)
	}
	chatSvc, err := chat.NewService(chat.ServiceDeps{
		Repo:   chatRepo,
		Logger: log,
	})
	if err != nil {
		return fmt.Errorf("init chat service: %w", err)
	}
	chatHandler := chat.NewHandler(chat.HandlerDeps{
		Env:             cfg.Env,
		Service:         chatSvc,
		ProjectsService: projectsSvc,
		Logger:          log,
	})

	realtimeRepo, err := realtime.NewPostgresTicketRepository(pool)
	if err != nil {
		return fmt.Errorf("init realtime ticket repository: %w", err)
	}
	realtimeHub, err = realtime.NewHub(realtime.HubDeps{
		Config:         cfg.WS,
		AccessResolver: projectsSvc,
		Logger:         log,
	})
	if err != nil {
		return fmt.Errorf("init realtime hub: %w", err)
	}
	authSvc.OnSessionRevoked = realtimeHub.DisconnectSession
	realtime.BindRequestHooks(realtimeHub, requestsSvc)
	realtime.BindChatHooks(realtimeHub, chatSvc)
	realtimeHandler := realtime.NewHandler(realtime.HandlerDeps{
		Env:              cfg.Env,
		WSConfig:         cfg.WS,
		AllowedOrigins:   cfg.Security.AllowedOrigins,
		SessionIdleTTL:   cfg.Auth.SessionIdleTTL,
		TrustedProxyHops: cfg.Security.TrustedProxyHops,
		Repo:             realtimeRepo,
		Hub:              realtimeHub,
		Audit:            auditSvc,
		Logger:           log,
	})

	asyncMailer, err := mailer.NewAsyncMailer(cfg.SMTP, log)
	if err != nil {
		return fmt.Errorf("init async smtp mailer: %w", err)
	}
	notificationsRepo, err := notifications.NewPostgresRepository(pool)
	if err != nil {
		return fmt.Errorf("init notifications repository: %w", err)
	}
	notificationsSvc, err := notifications.NewService(notifications.ServiceDeps{
		Repo:           notificationsRepo,
		Mailer:         asyncMailer,
		Realtime:       realtime.NewNotificationsBridge(realtimeHub),
		AppPublicURL:   cfg.SMTP.AppPublicURL,
		DebounceWindow: cfg.SMTP.DebounceWindow,
		Logger:         log,
	})
	if err != nil {
		return fmt.Errorf("init notifications service: %w", err)
	}
	notifications.BindDomainHooks(notificationsSvc, requestsSvc, invitesSvc, projectsSvc, chatSvc)
	realtime.BindInviteHooks(realtimeHub, invitesSvc, func(hookCtx context.Context, projectID uuid.UUID) ([]uuid.UUID, error) {
		recipients, listErr := notificationsRepo.ListProjectDevelopersAndOwners(hookCtx, projectID)
		if listErr != nil {
			return nil, listErr
		}
		ids := make([]uuid.UUID, 0, len(recipients))
		for _, rec := range recipients {
			ids = append(ids, rec.UserID)
		}
		return ids, nil
	})
	limiter := security.NewRateLimiter(security.RateLimiterConfig{
		MaxEntries:    cfg.Security.RateLimitMaxBuckets,
		AuditCooldown: cfg.Security.RateLimitAuditCooldown,
	})

	notificationsHandler := notifications.NewHandler(notifications.HandlerDeps{
		Env:              cfg.Env,
		Service:          notificationsSvc,
		Audit:            auditSvc,
		RateLimiter:      limiter,
		TrustedProxyHops: cfg.Security.TrustedProxyHops,
		Logger:           log,
	})

	auditMonitor := audit.NewAnomalyMonitor(
		audit.AnomalyMonitorConfig{
			Window:               cfg.SecurityAlerts.Window,
			Cooldown:             cfg.SecurityAlerts.Cooldown,
			AuthFailureThreshold: cfg.SecurityAlerts.AuthFailureThreshold,
			RateLimitThreshold:   cfg.SecurityAlerts.RateLimitThreshold,
			TurnstileThreshold:   cfg.SecurityAlerts.TurnstileThreshold,
			CSRFOriginThreshold:  cfg.SecurityAlerts.CSRFOriginThreshold,
		},
		audit.AlertDispatcherFunc(func(alertCtx context.Context, alert audit.SecurityAlertEvent) (int, error) {
			return notificationsSvc.NotifySecurityAlert(alertCtx, notifications.SecurityAlertInput{
				Category:         string(alert.Category),
				PrimaryEventType: string(alert.PrimaryEventType),
				ObservedCount:    alert.ObservedCount,
				Threshold:        alert.Threshold,
				Window:           alert.Window,
				Cooldown:         alert.Cooldown,
				SampleIPs:        alert.SampleIPs,
				TriggeredAt:      alert.TriggeredAt,
			})
		}),
		auditSvc,
		log,
	)
	auditSvc.AddOnRecordedHook(auditMonitor.Observe)
	auditHandler := auditapi.NewHandler(auditapi.HandlerDeps{
		Env:     cfg.Env,
		Service: auditSvc,
		Logger:  log,
	})

	handler := httpserver.NewAppHandler(httpserver.AppDeps{
		Env:               cfg.Env,
		Security:          cfg.Security,
		HealthChecker:     database.NewPoolPinger(pool),
		HealthTimeout:     cfg.DB.HealthTimeout,
		Audit:             auditSvc,
		Logger:            log,
		RateLimiter:       limiter,
		SessionMiddleware: auth.SessionMiddleware(authSvc, log),
		ExtraRoutes: func(mux *http.ServeMux) {
			authHandler.RegisterRoutes(mux, limiter)
			projectsHandler.RegisterRoutes(mux)
			invitesHandler.RegisterRoutes(mux, limiter)
			requestsHandler.RegisterRoutes(mux)
			chatHandler.RegisterRoutes(mux)
			realtimeHandler.RegisterRoutes(mux, limiter)
			notificationsHandler.RegisterRoutes(mux)
			auditHandler.RegisterRoutes(mux)
		},
	})
	srv := httpserver.NewServer(cfg.HTTP, handler)

	shutdownFn := func(shutdownCtx context.Context) {
		realtimeHub.Shutdown(shutdownCtx)
		auditMonitor.Shutdown(shutdownCtx)
		asyncMailer.Shutdown(shutdownCtx)
	}
	if err := httpserver.RunWithShutdown(ctx, srv, cfg.HTTP.ShutdownTimeout, log, shutdownFn); err != nil {
		log.Error("http server terminated with error", "error", err.Error())
		return err
	}

	log.Info("reqora api stopped cleanly")
	return nil
}
