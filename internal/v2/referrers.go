package v2

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"

	"dockyard/internal/storage"
)

const (
	ociIndex    = "application/vnd.oci.image.index.v1+json"
	ociManifest = "application/vnd.oci.image.manifest.v1+json"
)

type descriptor struct {
	MediaType    string            `json:"mediaType"`
	Digest       string            `json:"digest"`
	Size         int64             `json:"size"`
	ArtifactType string            `json:"artifactType,omitempty"`
	Annotations  map[string]string `json:"annotations,omitempty"`
}

type referrer struct {
	subject string // "" for a manifest attached to nothing
	desc    descriptor
}

// maxKnownManifests bounds the referrer cache; past it, it starts afresh.
const maxKnownManifests = 100_000

// referrerCache remembers what each manifest is attached to. A digest always
// names the same bytes, so an entry never goes stale: a repository's manifests
// are read once, then only new ones are. No index to keep in sync, and
// manifests pushed before this endpoint existed are found as well.
type referrerCache struct {
	mu    sync.Mutex
	known map[string]referrer
}

func (c *referrerCache) get(digest string) (referrer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.known[digest]
	return r, ok
}

func (c *referrerCache) put(digest string, r referrer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.known == nil || len(c.known) >= maxKnownManifests {
		c.known = make(map[string]referrer)
	}
	c.known[digest] = r
}

func describe(digest string, raw []byte) referrer {
	r := referrer{subject: storage.Subject(raw)}
	if r.subject == "" {
		return r
	}
	var m struct {
		ArtifactType string            `json:"artifactType"`
		Annotations  map[string]string `json:"annotations"`
		Config       struct {
			MediaType string `json:"mediaType"`
		} `json:"config"`
	}
	_ = json.Unmarshal(raw, &m) // Subject already parsed it
	if m.ArtifactType == "" {
		m.ArtifactType = m.Config.MediaType
	}
	r.desc = descriptor{
		MediaType: mediaType(raw), Digest: digest, Size: int64(len(raw)),
		ArtifactType: m.ArtifactType, Annotations: m.Annotations,
	}
	return r
}

// referrers — GET /v2/<name>/referrers/<digest>: the signatures, SBOMs and
// attestations attached to a manifest (OCI distribution spec 1.1). An image
// nothing is attached to, or an unknown one, has an empty list, never a 404:
// a 404 tells clients the whole API is missing.
func (h *Handler) referrers(w http.ResponseWriter, r *http.Request, name, digest string) {
	lister, ok := h.store.(storage.ManifestLister)
	if !ok {
		registryError(w, http.StatusNotFound, "UNSUPPORTED", "referrers are not available on this storage")
		return
	}
	digests, err := lister.ListManifests(name)
	if err != nil {
		registryError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}

	// Reading a manifest is a network call on S3: read the unseen ones side
	// by side.
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	var failed error
	var failedMu sync.Mutex
	for _, d := range digests {
		if _, seen := h.attached.get(d); seen {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			raw, _, err := h.store.GetManifest(name, d)
			if err == nil {
				h.attached.put(d, describe(d, raw))
				return
			}
			// Deleted since it was listed: nothing to report. Anything else
			// must not pass for "no signature".
			if exists, statErr := h.store.ManifestExists(name, d); statErr != nil || exists {
				failedMu.Lock()
				failed = err
				failedMu.Unlock()
			}
		}()
	}
	wg.Wait()
	if failed != nil {
		registryError(w, http.StatusInternalServerError, "UNKNOWN", failed.Error())
		return
	}

	wanted := r.URL.Query().Get("artifactType")
	list := []descriptor{}
	for _, d := range digests {
		ref, _ := h.attached.get(d)
		if ref.subject == digest && (wanted == "" || ref.desc.ArtifactType == wanted) {
			list = append(list, ref.desc)
		}
	}
	slices.SortFunc(list, func(a, b descriptor) int { return strings.Compare(a.Digest, b.Digest) })
	if wanted != "" {
		w.Header().Set("OCI-Filters-Applied", "artifactType")
	}
	w.Header().Set("Content-Type", ociIndex)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"schemaVersion": 2, "mediaType": ociIndex, "manifests": list,
	})
}
