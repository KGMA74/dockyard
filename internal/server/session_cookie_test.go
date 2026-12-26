package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The console's long-lived token stays out of reach of its scripts: it only
// travels in an HttpOnly cookie, which does nothing without the header that
// another site cannot send.
func TestConsoleSessionCookie(t *testing.T) {
	h := newTestServer(t, nil)
	call := func(path, body, bearer string, cookie *http.Cookie, console bool) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/admin/auth/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-Proto", "https")
		if console {
			req.Header.Set("X-Dockyard-Session", "cookie")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var doc map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &doc)
		return rec, doc
	}
	sent := func(rec *httptest.ResponseRecorder) *http.Cookie {
		t.Helper()
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("%d cookies, want 1", len(cookies))
		}
		return cookies[0]
	}
	const login = `{"username":"admin","password":"test-password"}`

	rec, doc := call("login", login, "", nil, true)
	first := sent(rec)
	if doc["token"] == nil || doc["refresh_token"] != nil {
		t.Fatalf("login body = %v, want the access token alone", doc)
	}
	if !first.HttpOnly || !first.Secure || first.SameSite != http.SameSiteStrictMode || first.Path != "/api/admin/auth" || first.MaxAge <= 0 {
		t.Fatalf("weak cookie: %+v", first)
	}

	if rec, _ := call("refresh", "{}", "", first, false); rec.Code != http.StatusBadRequest {
		t.Fatalf("refresh without the header = %d, want 400", rec.Code)
	}
	rec, doc = call("refresh", "{}", "", first, true)
	second := sent(rec)
	if rec.Code != http.StatusOK || doc["refresh_token"] != nil || second.Value == first.Value {
		t.Fatalf("refresh = %d %v", rec.Code, doc)
	}
	if rec, _ := call("refresh", "{}", "", first, true); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a used cookie = %d, want 401", rec.Code)
	}

	// Signing out ends the session even with an access token no longer valid.
	rec, _ = call("logout", "", "expired", second, true)
	if sent(rec).MaxAge >= 0 {
		t.Fatal("logout keeps the cookie")
	}
	if rec, _ := call("refresh", "{}", "", second, true); rec.Code != http.StatusUnauthorized {
		t.Fatalf("refresh after logout = %d, want 401", rec.Code)
	}

	// Scripts and the CLI: tokens in the body, no cookie.
	rec, doc = call("login", login, "", nil, false)
	if doc["refresh_token"] == nil || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("plain login = %v, %d cookies", doc, len(rec.Result().Cookies()))
	}

	// A session signed in before the cookie moves to it at its first renewal.
	refresh, _ := doc["refresh_token"].(string)
	rec, doc = call("refresh", `{"refresh_token":"`+refresh+`"}`, "", nil, true)
	if sent(rec).Value == "" || doc["refresh_token"] != nil {
		t.Fatalf("migration = %v", doc)
	}
}
