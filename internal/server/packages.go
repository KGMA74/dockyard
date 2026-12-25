package server

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"

	"dockyard/config"
	"dockyard/internal/packages"
	"dockyard/internal/reference"
	"dockyard/internal/upstream"

	"github.com/labstack/echo/v4"
)

// enablePackages turns on /maven, /npm, /pypi and /cargo, or explains why it cannot.
func (s *Server) enablePackages(cfg *config.Config) error {
	if s.mode != modeEmbedded {
		return errors.New("libraries need REGISTRY_MODE=embedded: in proxy and mirror modes the storage follows another registry")
	}
	u, err := url.Parse(cfg.PackagesPublicURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" {
		return errors.New("PACKAGES_PUBLIC_URL must be the address clients use, with no path, e.g. https://registry.example.com")
	}
	if cfg.PackagesMaxUploadMB <= 0 {
		return errors.New("PACKAGES_MAX_UPLOAD_MB must be positive")
	}
	backend, ok := s.backend.(packages.Backend)
	if !ok {
		return errors.New("this storage backend cannot hold libraries")
	}
	// On the data volume: the container image has no /tmp.
	svc, err := packages.New(backend, s.store, s.events, filepath.Join(cfg.StoragePath, "tmp-packages"))
	if err != nil {
		return err
	}
	s.packages = svc
	s.packagesPublicURL = cfg.PackagesPublicURL
	s.packagesMaxBytes = int64(cfg.PackagesMaxUploadMB) << 20
	for _, address := range []string{cfg.PackagesMavenUpstream, cfg.PackagesNpmUpstream, cfg.PackagesPypiUpstream} {
		if address == "" {
			continue
		}
		if err := upstream.CheckURL(address); err != nil {
			return fmt.Errorf("PACKAGES_MAVEN_UPSTREAM / PACKAGES_NPM_UPSTREAM / PACKAGES_PYPI_UPSTREAM: %w", err)
		}
	}
	if cfg.PackagesMavenUpstream != "" || cfg.PackagesNpmUpstream != "" || cfg.PackagesPypiUpstream != "" {
		if cfg.PackagesCacheMaxMB <= 0 {
			return errors.New("PACKAGES_CACHE_MAX_MB must be positive")
		}
		s.libraryCache, err = upstream.New(upstream.Config{
			Maven: cfg.PackagesMavenUpstream, Npm: cfg.PackagesNpmUpstream, Pypi: cfg.PackagesPypiUpstream, PublicURL: cfg.PackagesPublicURL,
			Dir: filepath.Join(cfg.StoragePath, "library-cache"), MaxBytes: int64(cfg.PackagesCacheMaxMB) << 20,
			IsPrivate: s.store.HasPackage,
		})
		if err != nil {
			return err
		}
		s.cachedFormats = packages.Cached{
			Maven: cfg.PackagesMavenUpstream != "", Npm: cfg.PackagesNpmUpstream != "", Pypi: cfg.PackagesPypiUpstream != "",
		}
	}
	go s.warnReservedImages()
	return nil
}

// warnReservedImages names the images that enabling libraries made
// unreachable: the pkg/ namespace is theirs now.
func (s *Server) warnReservedImages() {
	repos, err := s.backend.ListRepositories()
	if err != nil {
		slog.Warn("libraries: could not check for images under pkg/", "err", err)
		return
	}
	for _, repo := range repos {
		if reference.IsReserved(repo) && !reference.IsPackageRepo(repo) {
			slog.Warn("libraries: this image can no longer be pulled, pkg/ is reserved: set PACKAGES_ENABLED=false, copy it elsewhere, then enable again", "repository", repo)
		}
	}
}

// reserveLibraries keeps the registry protocol out of pkg/. Writing there
// would corrupt a library; reading would bypass the login libraries always
// require when V2_ANONYMOUS_PULL is on. With libraries off, only the
// repositories that can hold one stay closed.
func reserveLibraries(enabled bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name := reference.ParseV2Path(r.URL.Path).Name
			if reference.IsPackageRepo(name) || (enabled && reference.IsReserved(name)) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"errors":[{"code":"DENIED","message":"pkg/ is reserved for libraries: choose another image name"}]}` + "\n"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// imagesOnly guards the image operations that would change a library behind
// the index's back.
func imagesOnly(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if reference.IsPackageRepo(c.QueryParam("name")) {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "this repository holds a library: use /api/admin/packages"})
		}
		return next(c)
	}
}
