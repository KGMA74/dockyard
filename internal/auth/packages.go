package auth

import (
	"encoding/json"
	"fmt"
	"net/http"

	"dockyard/internal/reference"
)

// PackageMiddleware guards the library endpoints. Unlike /v2 there is no token
// exchange and no anonymous access: build tools send Basic credentials, and
// a private library must not become public because V2_ANONYMOUS_PULL opened
// the images (nor because V2_AUTH_ENABLED turned their login off).
//
// The repository checked is the one reference.ParsePackagePath returns, the
// same call the handlers route with.
func (m *Manager) PackageMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := m.basicAccount(w, r)
		if !ok {
			return
		}
		path, err := reference.ParsePackagePath(r.Method, r.URL.Path)
		if err != nil {
			// A build looking a library up must read "not here" and try its
			// next repository; a publication must read what is wrong.
			status := http.StatusBadRequest
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				status = http.StatusNotFound
			}
			WritePackageError(w, status, err.Error())
			return
		}
		// DELETE only exists for npm dist-tags, which publishing moves
		// around anyway; deleting a version is done from the console.
		action := ActionPush
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			action = ActionPull
		}
		if !Authorize(p, action, path.Repo) {
			// pip, uv, Composer and Go ask every index they know for every
			// package. What is not here must read as absent, or they stop;
			// what is here but closed must not, or they would take the public
			// package of that name instead.
			if asksEverywhere[path.Format] && action == ActionPull {
				if here, err := m.users.HasPackage(string(path.Format), path.Name); err == nil && !here {
					WritePackageError(w, http.StatusNotFound, "not found")
					return
				}
			}
			WritePackageError(w, http.StatusForbidden,
				fmt.Sprintf("%s is not allowed to %s %s", p.Username, action, path.Repo))
			return
		}
		next.ServeHTTP(w, WithPrincipal(r, p))
	})
}

var asksEverywhere = map[reference.PackageFormat]bool{
	reference.FormatPypi: true, reference.FormatComposer: true, reference.FormatGo: true,
}

// AccountMiddleware lets any account in, whatever its repository patterns:
// what is behind it is public elsewhere. It still takes an account, or
// Dockyard would serve the whole internet.
func (m *Manager) AccountMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := m.basicAccount(w, r); ok {
			next.ServeHTTP(w, WithPrincipal(r, p))
		}
	})
}

// basicAccount identifies the caller, or answers 401.
func (m *Manager) basicAccount(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	username, password, ok := r.BasicAuth()
	if ok {
		if p, ok := m.authenticate(username, password); ok {
			return p, true
		}
	}
	// Maven and Gradle first try without credentials and give up unless the
	// answer names the Basic scheme.
	w.Header().Set("WWW-Authenticate", `Basic realm="Dockyard"`)
	WritePackageError(w, http.StatusUnauthorized, "authentication required: use a Dockyard account or a robot account")
	return Principal{}, false
}

// WritePackageError answers with the "error" npm prints and the "errors" cargo
// prints; the other tools show the status, and the body in their debug output.
func WritePackageError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": message, "errors": []map[string]string{{"detail": message}},
	})
}
