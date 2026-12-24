package admin

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"dockyard/internal/auth"
	"dockyard/internal/cosign"
	"dockyard/internal/events"
	"dockyard/internal/metrics"
	"dockyard/internal/reference"
	"dockyard/internal/storage"
	"dockyard/internal/store"

	"github.com/labstack/echo/v4"
)

// treeBackend: local filesystem tree — LocalBackend only.
type treeBackend interface {
	Root() string
}

type Handler struct {
	store     storage.Backend
	treeStore treeBackend // non-nil for local only
	signing   *cosign.Policy
	db        *store.Store  // SQLite — scan results, used by Search
	hub       *events.Hub   // optional; manual GC publishes a "gc" event when set
	gcGrace   time.Duration // blobs younger than this survive GC (see storage.GCOptions)
	// pullPolicy flags tags the vulnerability policy blocks; nil = scanning off.
	pullPolicy PullPolicy
}

// SetPullPolicy enables the pull_blocked flag in tag lists.
func (h *Handler) SetPullPolicy(p PullPolicy) { h.pullPolicy = p }

func New(backend storage.Backend, signing *cosign.Policy, db *store.Store) *Handler {
	tree, _ := backend.(treeBackend)
	return &Handler{store: backend, treeStore: tree, signing: signing, db: db}
}

// SetGCGracePeriod protects recently written blobs from manual GC runs.
func (h *Handler) SetGCGracePeriod(d time.Duration) { h.gcGrace = d }

// SetHub makes manual GC (POST /gc) publish a "gc" event on completion (SSE + webhooks).
func (h *Handler) SetHub(hub *events.Hub) { h.hub = hub }

// GET /api/admin/repositories
func (h *Handler) GetRepositories(c echo.Context) error {
	repos, err := h.store.ListRepositories()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, err500(err))
	}
	type repoInfo struct {
		Name       string   `json:"name"`
		Tags       []string `json:"tags"`
		Total      int      `json:"total"`
		LastPushed string   `json:"last_pushed,omitempty"`
	}
	repos = storage.ImageRepositories(repos)
	result := make([]repoInfo, 0, len(repos))
	for _, name := range repos {
		if !auth.CanAccessRepo(c, name) {
			continue
		}
		tags, _ := h.store.ListTags(name)
		var lastPushed time.Time
		for _, tag := range tags {
			if pushedAt, err := h.store.TagPushedAt(name, tag); err == nil && pushedAt.After(lastPushed) {
				lastPushed = pushedAt
			}
		}
		info := repoInfo{Name: name, Tags: tags, Total: len(tags)}
		if !lastPushed.IsZero() {
			info.LastPushed = lastPushed.UTC().Format(time.RFC3339)
		}
		result = append(result, info)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"repositories": result,
		"total":        len(result),
	})
}

// GET /api/admin/repositories/tags?name=<image>
func (h *Handler) GetTags(c echo.Context) error {
	name := c.QueryParam("name")
	if name == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "query param 'name' required"})
	}
	tags, err := h.store.ListTags(name)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, err500(err))
	}
	result := summarizeTags(tags, func(tag string) TagSummary {
		summary := TagSummary{Tag: tag}
		if pushedAt, err := h.store.TagPushedAt(name, tag); err == nil {
			summary.PushedAt = pushedAt.UTC().Format(time.RFC3339)
		}
		if details, err := h.manifestDetails(name, tag); err == nil {
			applyDetails(&summary, details)
		} else {
			_, summary.Digest, _ = h.store.GetManifest(name, tag)
		}
		summary.Scan = tagScanInfo(h.db, summary.Digest)
		summary.PullBlocked = pullBlocked(h.pullPolicy, summary)
		return summary
	})
	return c.JSON(http.StatusOK, map[string]any{"name": name, "tags": result, "total": len(result)})
}

// GET /api/admin/repositories/manifest?name=<image>&reference=<tag-or-digest>
func (h *Handler) GetManifestDetails(c echo.Context) error {
	name := c.QueryParam("name")
	ref := c.QueryParam("reference")
	if !reference.ValidReference(ref) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "param 'reference' must be a tag or a sha256 digest"})
	}
	result, err := h.manifestDetails(name, ref)
	if err != nil {
		return c.JSON(http.StatusNotFound, err500(err))
	}
	return c.JSON(http.StatusOK, result)
}

// manifestDetails resolves reference and parses its manifest, tagging the
// result with signed status when cosign keys are configured. Shared by
// GetManifestDetails and GetTagDiff.
func (h *Handler) manifestDetails(name, ref string) (map[string]any, error) {
	raw, digest, err := h.store.GetManifest(name, ref)
	if err != nil {
		return nil, err
	}
	result, err := parseManifestDetails(raw, digest, func(blobDigest string) ([]byte, error) {
		rc, _, err := h.store.GetBlob(blobDigest)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rc.Close() }()
		return io.ReadAll(rc)
	}, func(manifestDigest string) ([]byte, error) {
		childRaw, _, err := h.store.GetManifest(name, manifestDigest)
		return childRaw, err
	})
	if err != nil {
		return nil, err
	}
	if h.signing.HasKeys() {
		result["signed"] = h.signing.Signed(cosign.BackendFetcher{Backend: h.store}, name, digest)
	}
	return result, nil
}

// GET /api/admin/repositories/diff?name=<image>&reference_a=<tag-or-digest>&reference_b=<tag-or-digest>
func (h *Handler) GetTagDiff(c echo.Context) error {
	name := c.QueryParam("name")
	refA := c.QueryParam("reference_a")
	refB := c.QueryParam("reference_b")
	if !reference.ValidReference(refA) || !reference.ValidReference(refB) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "params 'reference_a' and 'reference_b' must be tags or sha256 digests"})
	}
	a, err := h.manifestDetails(name, refA)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "reference_a: " + err.Error()})
	}
	b, err := h.manifestDetails(name, refB)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "reference_b: " + err.Error()})
	}
	return c.JSON(http.StatusOK, diffManifests(a, b))
}

// GET /api/admin/repositories/layer?name=<image>&digest=sha256:<layer-digest>
func (h *Handler) GetLayerEntries(c echo.Context) error {
	digest := c.QueryParam("digest")
	if !reference.ValidDigest(digest) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "param 'digest' must be sha256:<64 hex chars>"})
	}
	if entries, ok := layerEntriesCache.Get(digest); ok {
		return c.JSON(http.StatusOK, map[string]any{"digest": digest, "entries": entries, "count": len(entries)})
	}
	rc, _, err := h.store.GetBlob(digest)
	if err != nil {
		return c.JSON(http.StatusNotFound, err500(err))
	}
	defer func() { _ = rc.Close() }()
	entries, err := parseLayerEntries(rc)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, err500(err))
	}
	layerEntriesCache.Add(digest, entries)
	return c.JSON(http.StatusOK, map[string]any{"digest": digest, "entries": entries, "count": len(entries)})
}

// DELETE /api/admin/repositories/manifests?name=<image>&digest=sha256:<hash>
func (h *Handler) DeleteManifest(c echo.Context) error {
	name := c.QueryParam("name")
	digest := c.QueryParam("digest")
	if !reference.ValidDigest(digest) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "param 'digest' must be sha256:<64 hex chars>"})
	}
	if err := h.store.DeleteManifest(name, digest); err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": err.Error()})
	}
	return c.NoContent(http.StatusNoContent)
}

// DELETE /api/admin/repositories?name=<image>
func (h *Handler) DeleteRepository(c echo.Context) error {
	name := c.QueryParam("name")
	if name == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "query param 'name' required"})
	}
	if err := h.store.DeleteRepository(name); err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": err.Error()})
	}
	return c.NoContent(http.StatusNoContent)
}

// GET /api/admin/storage/stats
func (h *Handler) StorageStats(c echo.Context) error {
	stats, err := h.store.Stats()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, err500(err))
	}
	result := map[string]any{
		"total_size_bytes": stats.TotalSize,
		"total_size_human": humanSize(stats.TotalSize),
		"blob_count":       stats.BlobCount,
		"repo_count":       stats.RepoCount,
	}
	if h.treeStore != nil {
		result["storage_path"] = h.treeStore.Root()
	}
	return c.JSON(http.StatusOK, result)
}

// POST /api/admin/gc — removes blobs not referenced by any manifest.
//
//	?dryRun=true  report what would be removed, remove nothing
//	?force=true   ignore the grace period that protects recently pushed blobs
//	              (only safe when no push is in flight)
func (h *Handler) GarbageCollect(c echo.Context) error {
	dryRun := c.QueryParam("dryRun") == "true"
	grace := h.gcGrace
	if c.QueryParam("force") == "true" {
		grace = 0
	}
	start := time.Now()
	res, err := storage.CollectGarbage(h.store, storage.GCOptions{DryRun: dryRun, GracePeriod: grace})
	if errors.Is(err, storage.ErrGCUnsupported) {
		return c.JSON(http.StatusNotImplemented, map[string]string{
			"error": "garbage collection is only available in embedded mode (local and s3 backends), not in proxy mode",
		})
	}
	if err != nil {
		// CollectGarbage aborts before deleting anything when it cannot read
		// every manifest — say so, it is the reassuring half of the message.
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "garbage collection aborted, nothing was removed: " + err.Error(),
		})
	}
	if !dryRun {
		metrics.ObserveGC(res.FreedBytes, time.Since(start))
		if h.hub != nil {
			actor := ""
			if p, ok := auth.CurrentPrincipal(c); ok {
				actor = p.Username
			}
			h.hub.Publish(events.Event{Type: "gc", Actor: actor})
		}
	}
	return c.JSON(http.StatusOK, map[string]any{
		"removed":              res.Removed,
		"count":                len(res.Removed),
		"freed_bytes":          res.FreedBytes,
		"freed_human":          humanSize(res.FreedBytes),
		"dry_run":              dryRun,
		"scanned_blobs":        res.ScannedBlobs,
		"skipped_recent":       res.SkippedRecent,
		"failed":               res.Failed,
		"grace_period_seconds": int(grace.Seconds()),
	})
}

// GET /api/admin/storage/tree — storage tree for debugging
func (h *Handler) StorageTree(c echo.Context) error {
	if h.treeStore == nil {
		return c.JSON(http.StatusNotImplemented, map[string]string{
			"error": "storage tree is only available with the local storage backend",
		})
	}
	type entry struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	root := h.treeStore.Root()
	var entries []entry
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, _ := os.Stat(path)
		rel, _ := filepath.Rel(root, path)
		entries = append(entries, entry{Path: filepath.ToSlash(rel), Size: info.Size()})
		return nil
	})
	return c.JSON(http.StatusOK, map[string]any{"files": entries, "count": len(entries)})
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func err500(err error) map[string]string { return map[string]string{"error": err.Error()} }

func humanSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
