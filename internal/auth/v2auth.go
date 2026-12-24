package auth

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"dockyard/internal/reference"
	"dockyard/internal/store"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
)

// Docker token auth (distribution "token" scheme): an unauthenticated request
// to /v2/* is answered with a Bearer challenge pointing at /v2/token; the
// client (docker login/push/pull) then trades its Basic credentials for a JWT
// there and retries. See https://distribution.github.io/distribution/spec/auth/token/

const (
	// registryTokenTTL is short on purpose: docker re-requests a token
	// whenever it gets a 401, so nothing long-lived is needed.
	registryTokenTTL = 5 * time.Minute

	// v2Service is the service name announced in challenges and expected in
	// token requests.
	v2Service = "dockyard-registry"

	anonymousUser = "anonymous"
)

type ctxKey struct{}

// WithPrincipal / PrincipalFromRequest carry the authenticated identity across
// plain net/http handlers (the V2 engine is not echo-based).
func WithPrincipal(r *http.Request, p Principal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, p))
}

func PrincipalFromRequest(r *http.Request) (Principal, bool) {
	p, ok := r.Context().Value(ctxKey{}).(Principal)
	return p, ok
}

// v2Scope resolves the action and repository a V2 request needs. The path is
// split by reference.ParseV2Path — the same function the handlers route with —
// so the repository authorized here is exactly the one that gets served.
func v2Scope(r *http.Request) (Action, string) {
	route := reference.ParseV2Path(r.URL.Path)
	repo := route.Name
	// Following or cancelling an upload is part of pushing: reading an upload
	// must not be open to readers, nor cancelling one reserved to admins.
	if route.Route == reference.RouteUpload {
		return ActionPush, repo
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		return ActionPull, repo
	case http.MethodDelete:
		return ActionDelete, repo
	default: // POST, PUT, PATCH — uploads and manifest pushes
		return ActionPush, repo
	}
}

// IssueRegistryToken signs a short-lived token for the V2 protocol carrying
// the same role/repos claims the admin API uses. Robot tokens are marked so
// validate resolves them against the robot account. The audience confines it
// to /v2: the admin API refuses it. Scanner tokens come from
// IssueScannerToken, never from here.
func (m *Manager) IssueRegistryToken(p Principal) (string, error) {
	claims := jwt.MapClaims{
		"aud":   audRegistry,
		"sub":   p.Username,
		"role":  p.Role,
		"repos": p.RepoPatterns,
		"exp":   time.Now().Add(registryTokenTTL).Unix(),
		"iat":   time.Now().Unix(),
	}
	if p.RobotID != 0 {
		claims["rid"] = p.RobotID
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secrets[0])
}

// V2Token — GET /v2/token. Docker sends Basic credentials plus
// service/scope query params. With V2_ANONYMOUS_PULL, requests without
// credentials get a pull-only token.
func (m *Manager) V2Token(anonymousPull bool) echo.HandlerFunc {
	return func(c echo.Context) error {
		username, password, hasBasic := c.Request().BasicAuth()

		var p Principal
		switch {
		case hasBasic:
			var ok bool
			p, ok = m.authenticate(username, password)
			if !ok {
				return c.JSON(http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
			}
		case anonymousPull:
			// Anonymous tokens can only ever pull: role reader.
			p = Principal{Username: anonymousUser, Role: store.RoleReader}
		default:
			c.Response().Header().Set("WWW-Authenticate", `Basic realm="Dockyard Registry"`)
			return c.JSON(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		}

		tok, err := m.IssueRegistryToken(p)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "token generation failed"})
		}
		return c.JSON(http.StatusOK, map[string]any{
			"token":        tok,
			"access_token": tok, // some clients read this key instead
			"expires_in":   int(registryTokenTTL.Seconds()),
			"issued_at":    time.Now().UTC().Format(time.RFC3339),
		})
	}
}

// V2Middleware guards /v2/* with Bearer (token auth) or Basic, challenging
// unauthenticated clients toward /v2/token. With anonymousPull, pulls pass
// without credentials.
func (m *Manager) V2Middleware(anonymousPull bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			route := reference.ParseV2Path(r.URL.Path)
			// A malformed repository name must never reach pattern matching:
			// "team-a/../team-b/app" satisfies the pattern "team-a/*" yet
			// resolves to someone else's repository.
			if err := route.Validate(); err != nil {
				status, code := reference.V2Error(r.Method, err)
				writeV2Error(w, status, code, err.Error())
				return
			}
			action, repo := v2Scope(r)

			var p Principal
			authenticated := false
			header := r.Header.Get("Authorization")
			switch {
			case strings.HasPrefix(header, "Bearer "):
				var err error
				p, err = m.validate(strings.TrimPrefix(header, "Bearer "))
				if err != nil {
					m.challenge(w, r, repo, action, "invalid token")
					return
				}
				authenticated = true
			case strings.HasPrefix(header, "Basic "):
				username, password, _ := r.BasicAuth()
				var ok bool
				p, ok = m.authenticate(username, password)
				if !ok {
					m.challenge(w, r, repo, action, "invalid credentials")
					return
				}
				authenticated = true
			}

			if !authenticated {
				if anonymousPull && action == ActionPull {
					next.ServeHTTP(w, WithPrincipal(r, Principal{Username: anonymousUser, Role: store.RoleReader}))
					return
				}
				m.challenge(w, r, repo, action, "authentication required")
				return
			}
			// Endpoints this server does not recognise carry no repository
			// to check a restricted account against — and in proxy mode they
			// would be forwarded upstream as-is. Deny rather than guess.
			if route.Route == reference.RouteUnknown && len(p.RepoPatterns) > 0 {
				writeV2Error(w, http.StatusForbidden, "DENIED", "endpoint not available to accounts restricted to specific repositories")
				return
			}
			if !Authorize(p, action, repo) {
				writeV2Error(w, http.StatusForbidden, "DENIED",
					fmt.Sprintf("%s access to %s denied for role %s", action, repo, p.Role))
				return
			}
			next.ServeHTTP(w, WithPrincipal(r, p))
		})
	}
}

// challenge answers 401 with both token-auth and Basic challenges so plain
// `docker login` and token-aware clients both work.
func (m *Manager) challenge(w http.ResponseWriter, r *http.Request, repo string, action Action, msg string) {
	realm := fmt.Sprintf("%s://%s/v2/token", requestScheme(r), r.Host)
	bearer := fmt.Sprintf("Bearer realm=%q,service=%q", realm, v2Service)
	if repo != "" {
		scope := "pull"
		if action != ActionPull {
			scope = "pull,push"
		}
		bearer += fmt.Sprintf(",scope=%q", fmt.Sprintf("repository:%s:%s", repo, scope))
	}
	w.Header().Add("WWW-Authenticate", bearer)
	w.Header().Add("WWW-Authenticate", `Basic realm="Dockyard Registry"`)
	writeV2Error(w, http.StatusUnauthorized, "UNAUTHORIZED", msg)
}

func requestScheme(r *http.Request) string {
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		return proto
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func writeV2Error(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"errors":[{"code":%q,"message":%q}]}`, code, message)
}
