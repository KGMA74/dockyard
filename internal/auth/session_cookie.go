package auth

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
)

// The refresh token opens a session for 30 days. Scripts and the CLI read it
// from the response body; a browser should not be able to: a script injected
// in the page would read it from wherever the page keeps it. The console asks
// for it in a cookie that no script can read, sent back only to the
// authentication endpoints and never by another site.
const (
	sessionCookie     = "dockyard_session"
	sessionCookiePath = "/api/admin/auth"

	// sessionModeHeader set to "cookie" asks for the cookie. As a custom
	// header, another site cannot send it without a CORS preflight, so the
	// cookie alone never renews or ends a session.
	sessionModeHeader = "X-Dockyard-Session"
)

func wantsSessionCookie(c echo.Context) bool {
	return c.Request().Header.Get(sessionModeHeader) == "cookie"
}

func setSessionCookie(c echo.Context, value string, ttl time.Duration) {
	maxAge := int(ttl.Seconds())
	if value == "" {
		maxAge = -1
	}
	c.SetCookie(&http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     sessionCookiePath,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   requestScheme(c.Request()) == "https",
		SameSite: http.SameSiteStrictMode,
	})
}

// sendTokens answers a sign-in or a renewal, with the refresh token in the
// body or in the cookie.
func sendTokens(c echo.Context, body map[string]any) error {
	if refresh, ok := body["refresh_token"].(string); ok && wantsSessionCookie(c) {
		delete(body, "refresh_token")
		setSessionCookie(c, refresh, refreshTTL)
	}
	return c.JSON(http.StatusOK, body)
}

// cookieRefreshToken is the refresh token the browser holds, if any.
func cookieRefreshToken(c echo.Context) string {
	if !wantsSessionCookie(c) {
		return ""
	}
	cookie, err := c.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return cookie.Value
}
