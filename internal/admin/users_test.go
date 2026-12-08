package admin

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"dockyard/internal/store"

	"github.com/labstack/echo/v4"
)

// Single sign-on creates accounts named after the e-mail address. The console
// sends them percent-encoded (encodeURIComponent turns "@" into "%40"), and
// Echo routes on the raw path then, handing the handler the still-escaped
// parameter: the account must be found under its real name all the same.
func TestUsersHandler_EscapedUsername(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "dockyard.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.CreateUser("admin", "x", store.RoleAdmin, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateUser("jane.doe@example.com", "x", store.RoleReader, nil); err != nil {
		t.Fatal(err)
	}

	h := NewUsers(db)
	e := echo.New()
	e.PUT("/api/admin/users/:username", h.Update)
	e.DELETE("/api/admin/users/:username", h.Delete)

	req := httptest.NewRequest(http.MethodPut, "/api/admin/users/jane.doe%40example.com", strings.NewReader(`{"role":"pusher","repo_patterns":[]}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: status %d, body %s", rec.Code, rec.Body.String())
	}
	u, err := db.GetUser("jane.doe@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != store.RolePusher {
		t.Fatalf("role = %q, want %q", u.Role, store.RolePusher)
	}

	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/admin/users/jane.doe%40example.com", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE: status %d, body %s", rec.Code, rec.Body.String())
	}
	if _, err := db.GetUser("jane.doe@example.com"); err == nil {
		t.Fatal("user still exists after DELETE")
	}
}
