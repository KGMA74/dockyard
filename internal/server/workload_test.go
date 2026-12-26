package server

import (
	"net/http"
	"testing"
	"time"

	"dockyard/internal/auth"
	"dockyard/internal/store"

	"github.com/golang-jwt/jwt/v5"
)

func (idp *fakeIdP) workloadToken(claims jwt.MapClaims) string {
	idp.t.Helper()
	all := jwt.MapClaims{
		"iss": idp.server.URL, "aud": "https://registry.test", "sub": "x",
		"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(),
	}
	for k, v := range claims {
		all[k] = v
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, all)
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(idp.key)
	if err != nil {
		idp.t.Fatal(err)
	}
	return signed
}

func TestRobotSignsInWithATokenOfItsPlatform(t *testing.T) {
	l := newLibServer(t, nil)
	idp, stranger := newFakeIdP(t), newFakeIdP(t)
	identity := store.RobotIdentity{Issuer: idp.server.URL, Audience: "https://registry.test",
		Claims: map[string]store.ClaimValues{"repository": {"KGMA74/flowpay", "KGMA74/thil-gate"}, "ref": {"refs/tags/v*"}}}
	if err := auth.CheckIdentity(&identity); err != nil {
		t.Fatal(err)
	}
	r, err := l.store.CreateRobot("ci", "", store.RoleReader, []string{"team/*"}, "", "root", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.store.SetRobotIdentity(r.ID, identity); err != nil {
		t.Fatal(err)
	}
	good := jwt.MapClaims{"repository": "KGMA74/flowpay", "ref": "refs/tags/v1.2.0"}
	with := func(k string, v any) jwt.MapClaims {
		c := jwt.MapClaims{}
		for name, value := range good {
			c[name] = value
		}
		c[k] = v
		return c
	}
	for _, tc := range []struct {
		name, password string
		status         int
	}{
		{"its own pipeline", idp.workloadToken(good), http.StatusOK},
		{"one of several audiences", idp.workloadToken(with("aud", []string{"other", "https://registry.test"})), http.StatusOK},
		{"its other repository", idp.workloadToken(with("repository", "KGMA74/thil-gate")), http.StatusOK},
		{"another repository", idp.workloadToken(with("repository", "KGMA74/flowpay-evil")), http.StatusUnauthorized},
		{"a branch", idp.workloadToken(with("ref", "refs/heads/main")), http.StatusUnauthorized},
		{"no repository", idp.workloadToken(with("repository", nil)), http.StatusUnauthorized},
		{"token for another service", idp.workloadToken(with("aud", "https://pypi.org")), http.StatusUnauthorized},
		{"expired", idp.workloadToken(with("exp", time.Now().Add(-time.Hour).Unix())), http.StatusUnauthorized},
		{"another issuer", stranger.workloadToken(good), http.StatusUnauthorized},
		{"another issuer posing as ours", stranger.workloadToken(with("iss", idp.server.URL)), http.StatusUnauthorized},
		{"no password", "", http.StatusUnauthorized},
	} {
		req, _ := http.NewRequest("GET", l.url+"/v2/token", nil)
		req.SetBasicAuth("robot+ci", tc.password)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Errorf("%s: status = %d, want %d", tc.name, resp.StatusCode, tc.status)
		}
	}
}

func TestIdentityRulesThatTrustEveryoneAreRefused(t *testing.T) {
	ok := func() store.RobotIdentity {
		return store.RobotIdentity{Issuer: "https://token.actions.githubusercontent.com", Audience: "a", Claims: map[string]store.ClaimValues{"repository": {"me/x"}}}
	}
	id := ok()
	if err := auth.CheckIdentity(&id); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*store.RobotIdentity){
		"no claims":       func(i *store.RobotIdentity) { i.Claims = nil },
		"wildcard claim":  func(i *store.RobotIdentity) { i.Claims["repository"] = store.ClaimValues{"*"} },
		"leading star":    func(i *store.RobotIdentity) { i.Claims["repository"] = store.ClaimValues{"*/x"} },
		"star among many": func(i *store.RobotIdentity) { i.Claims["repository"] = store.ClaimValues{"me/x", "*"} },
		"no value":        func(i *store.RobotIdentity) { i.Claims["repository"] = store.ClaimValues{} },
		"empty value":     func(i *store.RobotIdentity) { i.Claims["repository"] = store.ClaimValues{"me/x", " "} },
		"no audience":     func(i *store.RobotIdentity) { i.Audience = " " },
		"plain http":      func(i *store.RobotIdentity) { i.Issuer = "http://idp.example.com" },
	} {
		id := ok()
		change(&id)
		if auth.CheckIdentity(&id) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
