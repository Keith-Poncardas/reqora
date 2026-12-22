package projects

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/security"
)

var (
	errProjectNotFoundAPI = security.NewAPIError(http.StatusNotFound, "not_found", "Project not found.")
	errProjectArchivedAPI = security.NewAPIError(http.StatusConflict, "project_archived", "This project is archived and read-only.")
)

// AuthorizeProject returns reusable HTTP middleware that enforces authentication,
// resolves the {projectId} path parameter against PostgreSQL, prevents project
// UUID enumeration by returning 404 not_found for invalid/unknown UUIDs and
// non-members, verifies the caller satisfies level (AccessAnyMember,
// AccessDeveloperOrOwner, or AccessOwnerOnly, returning 403 forbidden when an
// authorized member lacks sufficient privilege), and attaches ProjectContext to
// r.Context().
func AuthorizeProject(env config.Env, svc *Service, level ProjectAccessLevel, log *slog.Logger) func(http.Handler) http.Handler {
	requireAuth := auth.RequireAuth(env)
	return func(next http.Handler) http.Handler {
		return requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authSess, ok := auth.SessionFromContext(r.Context())
			if !ok {
				setNoStoreHeaders(w)
				security.WriteAPIError(w, security.ErrUnauthorized)
				return
			}

			projectID, err := uuid.Parse(r.PathValue("projectId"))
			if err != nil {
				setNoStoreHeaders(w)
				security.WriteAPIError(w, errProjectNotFoundAPI)
				return
			}

			proj, err := svc.ResolveProjectAccess(r.Context(), projectID, authSess.User.ID, authSess.User.GlobalRole)
			if err != nil {
				setNoStoreHeaders(w)
				if errors.Is(err, ErrProjectNotFound) {
					security.WriteAPIError(w, errProjectNotFoundAPI)
					return
				}
				security.HandleInternalError(w, r, log, err)
				return
			}

			if !roleSatisfiesAccessLevel(proj.MyRole, level) {
				setNoStoreHeaders(w)
				security.WriteAPIError(w, security.ErrForbidden)
				return
			}

			ctx := WithProjectContext(r.Context(), ProjectContext{
				Project:       proj,
				EffectiveRole: proj.MyRole,
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		}))
	}
}

// RequireActiveProject returns reusable HTTP middleware that blocks mutating
// operations on archived projects with HTTP 409 project_archived. It must be
// chained after AuthorizeProject.
func RequireActiveProject() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			projCtx, ok := ProjectFromContext(r.Context())
			if !ok {
				setNoStoreHeaders(w)
				security.WriteAPIError(w, errProjectNotFoundAPI)
				return
			}
			if projCtx.Project.IsArchived() {
				setNoStoreHeaders(w)
				security.WriteAPIError(w, errProjectArchivedAPI)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// roleSatisfiesAccessLevel checks whether effectiveRole meets the required
// project access level.
func roleSatisfiesAccessLevel(effectiveRole auth.GlobalRole, level ProjectAccessLevel) bool {
	switch level {
	case AccessAnyMember:
		return effectiveRole == auth.RoleOwner || effectiveRole == auth.RoleDeveloper || effectiveRole == auth.RoleClient
	case AccessDeveloperOrOwner:
		return effectiveRole == auth.RoleOwner || effectiveRole == auth.RoleDeveloper
	case AccessOwnerOnly:
		return effectiveRole == auth.RoleOwner
	default:
		return false
	}
}
