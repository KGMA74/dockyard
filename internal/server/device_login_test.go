package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockyard/internal/cli"
)

func post(t *testing.T, base, path, token string, body map[string]any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	status, out := apiCall(t, base, "POST", path, token, raw)
	var doc map[string]any
	_ = json.Unmarshal(out, &doc)
	return status, doc
}

func TestDeviceLogin(t *testing.T) {
	srv := httptest.NewServer(newTestServer(t, nil))
	defer srv.Close()
	_, session := post(t, srv.URL, "/api/admin/auth/login", "", map[string]any{"username": "admin", "password": "test-password"})
	jwt, _ := session["token"].(string)
	const device, token, decision = "/api/admin/auth/device", "/api/admin/auth/device/token", "/api/admin/auth/device/decision"
	start := func(client string) (string, string) {
		t.Helper()
		status, doc := post(t, srv.URL, device, "", map[string]any{"client": client})
		if status != 200 || doc["verification_path"] != "/cli?code="+doc["user_code"].(string) {
			t.Fatalf("start = %d %v", status, doc)
		}
		return doc["device_code"].(string), doc["user_code"].(string)
	}
	poll := func(code string, want int) map[string]any {
		t.Helper()
		status, doc := post(t, srv.URL, token, "", map[string]any{"device_code": code})
		if status != want {
			t.Fatalf("poll = %d, want %d: %v", status, want, doc)
		}
		return doc
	}
	decide := func(code, bearer string, approve bool, want int) {
		t.Helper()
		if status, doc := post(t, srv.URL, decision, bearer, map[string]any{"code": code, "approve": approve}); status != want {
			t.Fatalf("decision = %d, want %d: %v", status, want, doc)
		}
	}

	long, short := start("laptop\x1b[31m " + strings.Repeat("x", 200))
	if doc := poll(long, 202); doc["token"] != nil {
		t.Fatal("a session before the approval")
	}
	poll(short, 410) // the short code gives nothing
	if status, _ := apiCall(t, srv.URL, "GET", device+"?code="+short, "", nil); status != 401 {
		t.Errorf("details without an account = %d", status)
	}
	decide(short, "", true, 401)
	status, raw := apiCall(t, srv.URL, "GET", device+"?code="+strings.ToLower(strings.ReplaceAll(short, "-", "%20")), jwt, nil)
	var details map[string]any
	_ = json.Unmarshal(raw, &details)
	if status != 200 || details["user_code"] != short || len(details["client"].(string)) > 64 || strings.Contains(details["client"].(string), "\x1b") {
		t.Errorf("details = %d %s", status, raw)
	}
	decide("BBBB-BBBB", jwt, true, 404)
	decide(short, jwt, true, 200)
	decide(short, jwt, false, 404) // answered once
	doc := poll(long, 200)
	if doc["username"] != "admin" || doc["role"] != "admin" {
		t.Errorf("session = %v", doc)
	}
	if status, _ := apiCall(t, srv.URL, "GET", "/api/admin/auth/me", doc["token"].(string), nil); status != 200 {
		t.Errorf("the session does not work: %d", status)
	}
	poll(long, 410) // given out once

	long, short = start("other")
	decide(short, jwt, false, 200)
	poll(long, 403)
	poll(long, 410)
	if status, _ := post(t, srv.URL, token, "", map[string]any{}); status != 400 {
		t.Errorf("no code = %d", status)
	}
}

func TestCLIBrowserLogin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	srv := httptest.NewServer(newTestServer(t, nil))
	defer srv.Close()
	_, session := post(t, srv.URL, "/api/admin/auth/login", "", map[string]any{"username": "admin", "password": "test-password"})
	answer := func(approve bool) func(string) error {
		return func(page string) error {
			_, code, _ := strings.Cut(page, "/cli?code=")
			status, _ := post(t, srv.URL, "/api/admin/auth/device/decision", session["token"].(string), map[string]any{"code": code, "approve": approve})
			if !strings.HasPrefix(page, srv.URL) || status != 200 {
				t.Errorf("page %s, decision %d", page, status)
			}
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := cli.BrowserLogin(ctx, srv.URL+"/", &out, answer(false)); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("refused sign-in = %v", err)
	}
	if err := cli.BrowserLogin(ctx, srv.URL, &out, answer(true)); err != nil || !strings.Contains(out.String(), "as admin (admin)") {
		t.Fatalf("sign-in = %v\n%s", err, out.String())
	}
	info, err := os.Stat(filepath.Join(home, ".dockyard", "config.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("config = %v %v", info, err)
	}
	old := httptest.NewServer(nil) // a server without these endpoints
	defer old.Close()
	if err := cli.BrowserLogin(ctx, old.URL, &out, nil); err == nil || !strings.Contains(err.Error(), "-u") {
		t.Errorf("old server = %v", err)
	}
}
