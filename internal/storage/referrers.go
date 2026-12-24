package storage

import (
	"encoding/json"
	"log/slog"

	"dockyard/internal/reference"
)

// ManifestLister is implemented by backends that can list the manifests of a
// repository, tagged or not. Signatures, SBOMs and attestations attached to
// an image (OCI 1.1 "subject") carry no tag: this is the only way to find them.
type ManifestLister interface {
	ListManifests(name string) ([]string, error)
}

// maxReferrerDepth bounds the chain "signature of an SBOM of an image…".
const maxReferrerDepth = 4

// Subject returns the digest a manifest is attached to, or "".
func Subject(raw []byte) string {
	var m struct {
		Subject *struct {
			Digest string `json:"digest"`
		} `json:"subject"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Subject == nil || !reference.ValidDigest(m.Subject.Digest) {
		return ""
	}
	return m.Subject.Digest
}

// taggedDigests returns the digests the repository's tags point at.
func taggedDigests(b Backend, name string) (map[string]bool, error) {
	tags, err := b.ListTags(name)
	if err != nil {
		return nil, err
	}
	digests := make(map[string]bool, len(tags))
	for _, tag := range tags {
		if _, digest, err := b.GetManifest(name, tag); err == nil {
			digests[digest] = true
		}
	}
	return digests, nil
}

// dropReferrers removes the untagged manifests attached to one that was just
// deleted: a signature of nothing is unreachable, and it would keep its blobs
// alive for ever. Best effort, the deletion itself already happened.
func dropReferrers(b interface {
	Backend
	ManifestLister
	ManifestEditor
}, name, digest string, depth int) {
	if depth >= maxReferrerDepth {
		return
	}
	manifests, err := b.ListManifests(name)
	if err != nil {
		slog.Warn("storage: list referrers", "repository", name, "digest", digest, "err", err)
		return
	}
	var attached []string
	for _, d := range manifests {
		if raw, _, err := b.GetManifest(name, d); err == nil && Subject(raw) == digest {
			attached = append(attached, d)
		}
	}
	if len(attached) == 0 {
		return
	}
	tagged, err := taggedDigests(b, name)
	if err != nil {
		return
	}
	for _, d := range attached {
		if tagged[d] {
			continue
		}
		if err := b.DropManifest(name, d); err != nil {
			slog.Warn("storage: drop referrer", "repository", name, "digest", d, "err", err)
			continue
		}
		dropReferrers(b, name, d, depth+1)
	}
}
