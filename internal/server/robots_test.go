package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

type createdRobot struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Secret   string `json:"secret"`
}

func createRobot(t *testing.T, base, adminJWT string, body map[string]any) createdRobot {
	t.Helper()
	raw, _ := json.Marshal(body)
	status, resp := apiCall(t, base, http.MethodPost, "/api/admin/robots", adminJWT, raw)
	if status != http.StatusCreated {
		t.Fatalf("create robot = %d: %s", status, resp)
	}
	var r createdRobot
	if err := json.Unmarshal(resp, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func basicStatus(t *testing.T, base, method, path, user, pass string) int {
	t.Helper()
	req, _ := http.NewRequest(method, base+path, nil)
	req.SetBasicAuth(user, pass)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestRobotAccounts(t *testing.T) {
	srv := httptest.NewServer(newTestServer(t, func(s *Server) { s.v2AuthEnabled = true }))
	t.Cleanup(srv.Close)
	adminJWT := loginAs(t, srv.URL, "admin", "test-password")

	ci := createRobot(t, srv.URL, adminJWT, map[string]any{
		"name": "ci-team-a", "role": "pusher", "repo_patterns": []string{"team-a/*"},
	})
	if ci.Username != "robot+ci-team-a" || !strings.HasPrefix(ci.Secret, "dkr_") {
		t.Fatalf("unexpected robot credentials: %+v", ci)
	}

	t.Run("pushes within its patterns through docker token auth", func(t *testing.T) {
		token := fetchToken(t, srv.URL, ci.Username, ci.Secret)
		pushImage(t, srv.URL, token, "team-a/app", "1.0")
		if got := authedStatus(t, srv.URL, http.MethodGet, "/v2/team-a/app/manifests/1.0", token, nil); got != http.StatusOK {
			t.Fatalf("robot pull = %d", got)
		}
		if got := authedStatus(t, srv.URL, http.MethodPut, "/v2/team-b/app/manifests/1.0", token, []byte(`{}`)); got != http.StatusForbidden {
			t.Fatalf("robot push outside its patterns = %d, want 403", got)
		}
	})

	t.Run("cannot delete, even within its patterns", func(t *testing.T) {
		token := fetchToken(t, srv.URL, ci.Username, ci.Secret)
		if got := authedStatus(t, srv.URL, http.MethodDelete, "/v2/team-a/app/manifests/1.0", token, nil); got != http.StatusForbidden {
			t.Fatalf("robot delete = %d, want 403", got)
		}
	})

	t.Run("works with Basic auth on every request", func(t *testing.T) {
		if got := basicStatus(t, srv.URL, http.MethodGet, "/v2/team-a/app/manifests/1.0", ci.Username, ci.Secret); got != http.StatusOK {
			t.Fatalf("basic pull = %d", got)
		}
		if got := basicStatus(t, srv.URL, http.MethodGet, "/v2/team-a/app/manifests/1.0", ci.Username, "dkr_wrong"); got != http.StatusUnauthorized {
			t.Fatalf("wrong secret = %d, want 401", got)
		}
	})

	t.Run("cannot use the admin API or the console", func(t *testing.T) {
		token := fetchToken(t, srv.URL, ci.Username, ci.Secret)
		if status, _ := apiCall(t, srv.URL, http.MethodGet, "/api/admin/repositories", token, nil); status != http.StatusForbidden {
			t.Fatalf("robot token on admin API = %d, want 403", status)
		}
		body, _ := json.Marshal(map[string]string{"username": ci.Username, "password": ci.Secret})
		if status, _ := apiCall(t, srv.URL, http.MethodPost, "/api/admin/auth/login", "", body); status != http.StatusUnauthorized {
			t.Fatalf("robot console login = %d, want 401", status)
		}
	})

	t.Run("listing never shows the secret", func(t *testing.T) {
		status, raw := apiCall(t, srv.URL, http.MethodGet, "/api/admin/robots", adminJWT, nil)
		if status != http.StatusOK {
			t.Fatalf("list = %d", status)
		}
		if strings.Contains(string(raw), ci.Secret) || strings.Contains(string(raw), "secret_hash") {
			t.Fatalf("robot list leaks the secret: %s", raw)
		}
	})

	t.Run("rotating invalidates the old secret at once", func(t *testing.T) {
		token := fetchToken(t, srv.URL, ci.Username, ci.Secret)
		status, raw := apiCall(t, srv.URL, http.MethodPost, "/api/admin/robots/"+strconv.FormatInt(ci.ID, 10)+"/secret", adminJWT, []byte(`{}`))
		if status != http.StatusOK {
			t.Fatalf("rotate = %d: %s", status, raw)
		}
		var rotated createdRobot
		_ = json.Unmarshal(raw, &rotated)
		if got := basicStatus(t, srv.URL, http.MethodGet, "/v2/team-a/app/manifests/1.0", ci.Username, ci.Secret); got != http.StatusUnauthorized {
			t.Fatalf("old secret after rotation = %d, want 401", got)
		}
		if got := basicStatus(t, srv.URL, http.MethodGet, "/v2/team-a/app/manifests/1.0", ci.Username, rotated.Secret); got != http.StatusOK {
			t.Fatalf("new secret = %d", got)
		}
		// Tokens already issued stay valid until they expire (5 minutes):
		// rotation is for leaked secrets, deletion is the kill switch.
		_ = token
	})

	t.Run("deleting kills outstanding registry tokens immediately", func(t *testing.T) {
		reader := createRobot(t, srv.URL, adminJWT, map[string]any{"name": "k8s-pull", "role": "reader"})
		token := fetchToken(t, srv.URL, reader.Username, reader.Secret)
		if got := authedStatus(t, srv.URL, http.MethodGet, "/v2/team-a/app/manifests/1.0", token, nil); got != http.StatusOK {
			t.Fatalf("reader robot pull = %d", got)
		}
		if status, _ := apiCall(t, srv.URL, http.MethodDelete, "/api/admin/robots/"+strconv.FormatInt(reader.ID, 10), adminJWT, nil); status != http.StatusOK {
			t.Fatalf("delete = %d", status)
		}
		if got := authedStatus(t, srv.URL, http.MethodGet, "/v2/team-a/app/manifests/1.0", token, nil); got != http.StatusUnauthorized {
			t.Fatalf("deleted robot's token = %d, want 401", got)
		}
	})

	t.Run("rejects admin role, bad names and duplicates", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"name": "ops", "role": "admin"},
			{"name": "Bad Name", "role": "reader"},
			{"name": "ci-team-a", "role": "reader"},
		} {
			raw, _ := json.Marshal(body)
			if status, _ := apiCall(t, srv.URL, http.MethodPost, "/api/admin/robots", adminJWT, raw); status != http.StatusBadRequest && status != http.StatusConflict {
				t.Errorf("create %v = %d, want 400/409", body, status)
			}
		}
	})
}

func TestRobotEdit(t *testing.T) {
	srv := httptest.NewServer(newTestServer(t, func(s *Server) { s.v2AuthEnabled = true }))
	t.Cleanup(srv.Close)
	adminJWT := loginAs(t, srv.URL, "admin", "test-password")
	put := func(id int64, body map[string]any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		status, resp := apiCall(t, srv.URL, http.MethodPut, "/api/admin/robots/"+strconv.FormatInt(id, 10), adminJWT, raw)
		var out map[string]any
		_ = json.Unmarshal(resp, &out)
		return status, out
	}

	ci := createRobot(t, srv.URL, adminJWT, map[string]any{
		"name": "ci", "role": "reader", "repo_patterns": []string{"team-a/*"}, "expires_in_days": 30,
	})
	token := fetchToken(t, srv.URL, ci.Username, ci.Secret)
	if got := authedStatus(t, srv.URL, http.MethodPut, "/v2/team-b/app/manifests/1.0", token, []byte(`{}`)); got != http.StatusForbidden {
		t.Fatalf("reader push = %d, want 403", got)
	}

	status, out := put(ci.ID, map[string]any{"description": "CI of team B", "role": "pusher", "repo_patterns": []string{"team-b/*"}})
	if status != http.StatusOK || out["role"] != "pusher" || out["description"] != "CI of team B" || out["expires_at"] == nil {
		t.Fatalf("edit = %d %v: the expiry stays when not sent", status, out)
	}
	// Same secret, new rights.
	token = fetchToken(t, srv.URL, ci.Username, ci.Secret)
	pushImage(t, srv.URL, token, "team-b/app", "1.0")

	if status, out = put(ci.ID, map[string]any{"role": "pusher", "repo_patterns": []string{"team-b/*"}, "expires_in_days": 0}); status != http.StatusOK || out["expires_at"] != nil {
		t.Errorf("never expire = %d %v", status, out)
	}
	for name, body := range map[string]map[string]any{
		"admin role":    {"role": "admin"},
		"bad pattern":   {"role": "reader", "repo_patterns": []string{"../x"}},
		"long lifetime": {"role": "reader", "expires_in_days": 99999},
		"identity on a secret robot": {"role": "reader", "identity": map[string]any{
			"issuer": "https://token.actions.githubusercontent.com", "audience": "a", "claims": map[string]any{"repository": "me/x"}}},
	} {
		if status, _ := put(ci.ID, body); status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, status)
		}
	}
	if status, _ := put(999, map[string]any{"role": "reader"}); status != http.StatusNotFound {
		t.Errorf("unknown robot = %d, want 404", status)
	}

	// A robot without a secret: its rule can take several repositories.
	gh := createRobot(t, srv.URL, adminJWT, map[string]any{
		"name": "sdk", "role": "pusher", "repo_patterns": []string{"pkg/*"},
		"identity": map[string]any{"issuer": "https://token.actions.githubusercontent.com", "audience": "https://registry.test",
			"claims": map[string]any{"repository": "kgmadev/flowpay-draft", "ref": "refs/tags/sdk-v*"}},
	})
	status, out = put(gh.ID, map[string]any{"role": "pusher", "repo_patterns": []string{"pkg/*"},
		"identity": map[string]any{"issuer": "https://token.actions.githubusercontent.com", "audience": "https://registry.test",
			"claims": map[string]any{"repository": []string{"kgmadev/flowpay-draft", "KGMA74/thil-gate", "KGMA74/thil-gate"}, "ref": "refs/tags/sdk-v*"}}})
	claims, _ := out["identity"].(map[string]any)["claims"].(map[string]any)
	if status != http.StatusOK || len(claims["repository"].([]any)) != 2 || claims["ref"] != "refs/tags/sdk-v*" {
		t.Fatalf("edit identity = %d %v: duplicates dropped, one value stays a string", status, out)
	}
	if status, _ := put(gh.ID, map[string]any{"role": "pusher", "identity": map[string]any{"issuer": "https://token.actions.githubusercontent.com",
		"audience": "a", "claims": map[string]any{"repository": []string{"me/x", "*"}}}}); status != http.StatusBadRequest {
		t.Errorf("a wildcard among the repositories = %d, want 400", status)
	}
	// Its secret stays gone.
	if status, _ := apiCall(t, srv.URL, http.MethodPost, "/api/admin/robots/"+strconv.FormatInt(gh.ID, 10)+"/secret", adminJWT, []byte(`{}`)); status != http.StatusBadRequest {
		t.Errorf("rotate after edit = %d, want 400", status)
	}
}
