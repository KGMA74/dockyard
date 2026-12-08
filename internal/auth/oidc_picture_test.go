package auth

import "testing"

// The profile picture follows the provider at every sign-in, only ever holds
// an https address, and stays off when no claim is configured: providers do
// not all send one, and some put something else under that name.
func TestOIDCPictureSync(t *testing.T) {
	m := newManager(t)
	cfg := normalizeOIDC(OIDCConfig{DefaultRole: "reader", PictureClaim: "picture"})
	signIn := func(cfg OIDCConfig, picture any) string {
		t.Helper()
		claims := map[string]any{"preferred_username": "jane@example.com"}
		if picture != nil {
			claims["picture"] = picture
		}
		u, reason, err := m.provisionOIDCUser(cfg, "https://idp.example|jane", claims)
		if err != nil {
			t.Fatalf("sign-in refused (%s): %v", reason, err)
		}
		stored, err := m.users.GetUser("jane@example.com")
		if err != nil {
			t.Fatal(err)
		}
		if stored.PictureURL != u.PictureURL {
			t.Fatalf("returned picture %q, stored %q", u.PictureURL, stored.PictureURL)
		}
		return stored.PictureURL
	}

	const first = "https://authz.example.com/v1/pictures/public/0123.webp"
	if got := signIn(cfg, first); got != first {
		t.Fatalf("first sign-in: picture %q, want %q", got, first)
	}
	const second = "https://authz.example.com/v1/pictures/public/4567.webp"
	if got := signIn(cfg, second); got != second {
		t.Fatalf("changed at the provider: picture %q, want %q", got, second)
	}
	if got := signIn(cfg, nil); got != "" {
		t.Fatalf("removed at the provider: picture %q, want none", got)
	}
	for _, bad := range []any{
		"http://authz.example.com/p.webp",
		"javascript:alert(1)",
		"data:image/png;base64,AAAA",
		"https://user:pass@authz.example.com/p.webp",
		"/relative.webp",
		42,
	} {
		if got := signIn(cfg, bad); got != "" {
			t.Fatalf("picture claim %v kept as %q", bad, got)
		}
	}

	signIn(cfg, first)
	off := cfg
	off.PictureClaim = ""
	if got := signIn(off, second); got != "" {
		t.Fatalf("pictures off: picture %q, want none", got)
	}
}
