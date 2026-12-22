package invites

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultTurnstileTimeout  = 5 * time.Second
	maxTurnstileResponseBody = 16 * 1024
)

// TurnstileResult summarizes the outcome of a server-side Cloudflare Turnstile
// Siteverify API call without carrying raw tokens or secrets.
type TurnstileResult struct {
	Success    bool
	Hostname   string
	ErrorCodes []string
}

// TurnstileVerifier defines the server-side anti-bot verification contract for
// client project access requests.
type TurnstileVerifier interface {
	Verify(ctx context.Context, token string, remoteIP string) (TurnstileResult, error)
}

// HTTPTurnstileConfig configures an HTTPTurnstileVerifier.
type HTTPTurnstileConfig struct {
	SecretKey        string
	VerifyURL        string
	AllowedHostnames []string
	HTTPClient       *http.Client
}

// HTTPTurnstileVerifier validates Cloudflare Turnstile tokens against the
// configured Siteverify endpoint using bounded timeouts and optional hostname
// allowlist verification.
type HTTPTurnstileVerifier struct {
	secretKey        string
	verifyURL        string
	allowedHostnames map[string]struct{}
	client           *http.Client
}

// NewHTTPTurnstileVerifier constructs an HTTPTurnstileVerifier.
func NewHTTPTurnstileVerifier(cfg HTTPTurnstileConfig) (*HTTPTurnstileVerifier, error) {
	secret := strings.TrimSpace(cfg.SecretKey)
	if secret == "" {
		return nil, errors.New("turnstile verifier requires a non-empty secret key")
	}
	verifyURL := strings.TrimSpace(cfg.VerifyURL)
	if verifyURL == "" {
		return nil, errors.New("turnstile verifier requires a non-empty verify URL")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultTurnstileTimeout}
	}
	allow := make(map[string]struct{}, len(cfg.AllowedHostnames))
	for _, host := range cfg.AllowedHostnames {
		h := strings.ToLower(strings.TrimSpace(host))
		if h != "" {
			allow[h] = struct{}{}
		}
	}
	return &HTTPTurnstileVerifier{
		secretKey:        secret,
		verifyURL:        verifyURL,
		allowedHostnames: allow,
		client:           client,
	}, nil
}

type siteverifyResponse struct {
	Success    bool     `json:"success"`
	Hostname   string   `json:"hostname"`
	ErrorCodes []string `json:"error-codes"`
}

// Verify posts token and optional remoteIP to Cloudflare Siteverify and checks
// success plus any configured allowed hostnames.
func (v *HTTPTurnstileVerifier) Verify(ctx context.Context, token string, remoteIP string) (TurnstileResult, error) {
	trimmedToken := strings.TrimSpace(token)
	if trimmedToken == "" {
		return TurnstileResult{
			Success:    false,
			ErrorCodes: []string{"missing-input-response"},
		}, nil
	}

	form := url.Values{}
	form.Set("secret", v.secretKey)
	form.Set("response", trimmedToken)
	if ip := strings.TrimSpace(remoteIP); ip != "" {
		form.Set("remoteip", ip)
	}

	// #nosec G704 -- verifyURL is operator-configured (HTTPS-enforced in production), never user input.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.verifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return TurnstileResult{}, fmt.Errorf("build turnstile request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	// #nosec G704 -- v.client targets only operator-configured Turnstile Siteverify URL with bounded timeout.
	resp, err := v.client.Do(req)
	if err != nil {
		return TurnstileResult{}, fmt.Errorf("turnstile request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TurnstileResult{}, fmt.Errorf("turnstile verifier returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTurnstileResponseBody))
	if err != nil {
		return TurnstileResult{}, fmt.Errorf("read turnstile response: %w", err)
	}

	var parsed siteverifyResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return TurnstileResult{}, fmt.Errorf("decode turnstile response: %w", err)
	}

	result := TurnstileResult{
		Success:    parsed.Success,
		Hostname:   strings.ToLower(strings.TrimSpace(parsed.Hostname)),
		ErrorCodes: parsed.ErrorCodes,
	}

	if result.Success && len(v.allowedHostnames) > 0 {
		if _, ok := v.allowedHostnames[result.Hostname]; !ok {
			result.Success = false
			result.ErrorCodes = append(result.ErrorCodes, "hostname-mismatch")
		}
	}

	return result, nil
}
