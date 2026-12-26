package packages

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"dockyard/internal/auth"
	"dockyard/internal/reference"
	"dockyard/internal/store"
)

// Audit is the part of the audit recorder the endpoints use.
type Audit interface {
	Record(actor, action, repo, tag, ip, result, details string)
	ClientIP(r *http.Request) string
}

// Handler serves /maven, /npm, /pypi, /cargo, /composer and /go. It must sit behind
// auth.Manager.PackageMiddleware.
type Handler struct {
	svc       *Service
	publicURL string // no trailing slash
	maxBytes  int64
	audit     Audit
	// npmPublish bounds npm publications in progress: each one is held in
	// memory whole (a tarball inside a JSON document).
	npmPublish chan struct{}
}

func NewHandler(svc *Service, publicURL string, maxBytes int64, audit Audit) *Handler {
	return &Handler{svc: svc, publicURL: publicURL, maxBytes: maxBytes, audit: audit, npmPublish: make(chan struct{}, 4)}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// These files come from whoever may publish, and share an origin with
	// the console: never let a browser run one.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")

	path, err := reference.ParsePackagePath(r.Method, r.URL.Path)
	if err != nil {
		h.fail(w, r, badRequest{err})
		return
	}
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	put := r.Method == http.MethodPut
	switch {
	case path.Route == reference.MavenFile && read:
		err = h.serveFile(w, r, path)
	case path.Route == reference.MavenFile && put:
		err = h.mavenPut(w, r, path)
	case path.Route == reference.MavenFileChecksum && read:
		err = h.mavenChecksum(w, path)
	case path.Route == reference.MavenFileChecksum && put:
		err = h.mavenVerify(w, r, path)
	case path.Route == reference.MavenMetadata && read:
		err = h.mavenMetadata(w, path)
	case path.Route == reference.MavenMetadataWrite:
		w.WriteHeader(http.StatusCreated)
	case path.Route == reference.NpmPackage && read:
		err = h.npmDocument(w, path)
	case path.Route == reference.NpmPackage && put:
		err = h.npmPut(w, r, path)
	case path.Route == reference.NpmTarball && read:
		err = h.serveFile(w, r, path)
	case path.Route == reference.NpmDistTags:
		err = h.npmDistTags(w, r, path)
	case path.Route == reference.NpmPing && read:
		writeJSON(w, map[string]string{})
	case path.Route == reference.NpmWhoami && read:
		writeJSON(w, map[string]string{"username": actor(r)})
	case path.Route == reference.PypiUpload:
		err = h.pypiUpload(w, r, path)
	case path.Route == reference.PypiProject && read:
		err = h.pypiProject(w, r, path)
	case path.Route == reference.PypiFile && read:
		err = h.serveFile(w, r, path)
	case path.Route == reference.CargoConfig && read:
		h.cargoConfig(w)
	case path.Route == reference.CargoIndex && read:
		err = h.cargoIndex(w, path)
	case path.Route == reference.CargoDownload && read:
		err = h.serveFile(w, r, path)
	case path.Route == reference.CargoPublish:
		err = h.cargoPublish(w, r, path)
	case path.Route == reference.CargoSearch && read:
		err = h.cargoSearch(w, r)
	case path.Route == reference.CargoYank && r.Method == http.MethodDelete:
		err = h.cargoYank(w, path, true)
	case path.Route == reference.CargoUnyank && put:
		err = h.cargoYank(w, path, false)
	case path.Route == reference.ComposerRoot && read:
		h.composerRoot(w)
	case path.Route == reference.ComposerPackage && read:
		err = h.composerPackage(w, path)
	case path.Route == reference.ComposerFile && read:
		err = h.serveFile(w, r, path)
	case path.Route == reference.ComposerFile && put:
		err = h.composerPublish(w, r, path)
	case path.Route == reference.GoList && read, path.Route == reference.GoLatest && read,
		path.Route == reference.GoInfo && read, path.Route == reference.GoMod && read:
		err = h.goDocument(w, path)
	case path.Route == reference.GoZip && read:
		err = h.goZip(w, r, path)
	case path.Route == reference.GoZip && put:
		err = h.goPublish(w, r, path)
	default:
		auth.WritePackageError(w, http.StatusMethodNotAllowed,
			"not supported: versions are deleted from the Dockyard console")
	}
	if err != nil {
		h.fail(w, r, err)
	}
}

// badRequest marks an error the client caused; its text is shown as is.
type badRequest struct{ error }

func (e badRequest) Unwrap() error { return e.error }

// forbidden marks a refusal for lack of rights.
type forbidden struct{ error }

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	var quota *store.QuotaExceeded
	var bad badRequest
	var denied forbidden
	switch {
	case errors.Is(err, ErrNotFound):
		auth.WritePackageError(w, http.StatusNotFound, "not found")
	case errors.Is(err, ErrImmutable):
		auth.WritePackageError(w, http.StatusConflict, err.Error())
	case errors.As(err, &tooLarge):
		auth.WritePackageError(w, http.StatusRequestEntityTooLarge,
			"file larger than the limit set by PACKAGES_MAX_UPLOAD_MB")
	case errors.As(err, &quota):
		auth.WritePackageError(w, http.StatusInsufficientStorage, quota.Error())
	case errors.As(err, &denied):
		auth.WritePackageError(w, http.StatusForbidden, denied.Error())
	case errors.As(err, &bad):
		auth.WritePackageError(w, http.StatusBadRequest, bad.Error())
	default:
		slog.Error("packages: request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		auth.WritePackageError(w, http.StatusInternalServerError, "internal error")
	}
}

func (h *Handler) serveFile(w http.ResponseWriter, r *http.Request, path reference.PackagePath) error {
	f, content, err := h.svc.Open(path.Repo, path.Version, path.Filename)
	if err != nil {
		return err
	}
	defer func() { _ = content.Close() }()
	w.Header().Set("Content-Type", f.MediaType)
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	w.Header().Set("ETag", `"`+f.Digest+`"`)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, content)
	}
	return nil
}

// recordPublish audits a new version, and refused attempts to change one.
// Not every file: a Maven version is a handful of uploads.
func (h *Handler) recordPublish(r *http.Request, path reference.PackagePath, version string, created bool, err error) {
	if h.audit == nil || (!created && !errors.Is(err, ErrImmutable)) {
		return
	}
	status := http.StatusCreated
	if err != nil {
		status = http.StatusConflict
	}
	h.audit.Record(actor(r), "publish-library", path.Repo, version, h.audit.ClientIP(r), strconv.Itoa(status), path.Name)
}

func actor(r *http.Request) string {
	p, _ := auth.PrincipalFromRequest(r)
	return p.Username
}
