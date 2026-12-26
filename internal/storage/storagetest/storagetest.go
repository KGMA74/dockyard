// Package storagetest provides a reusable conformance suite for storage.Backend
// implementations. Any backend (local, S3, future ones) can be validated with:
//
//	storagetest.RunBackendContract(t, func(t *testing.T) storage.Backend { ... })
package storagetest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"dockyard/internal/storage"
)

// Digest returns the canonical sha256 digest string for content.
func Digest(content []byte) string {
	h := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(h[:])
}

// ManifestFor builds a minimal Docker v2 manifest referencing the given config
// and layer digests, in the shape ReferencedBlobs() parses for GC.
func ManifestFor(configDigest string, layerDigests ...string) []byte {
	var layers []string
	for _, d := range layerDigests {
		layers = append(layers, fmt.Sprintf(`{"digest":%q,"size":0}`, d))
	}
	return fmt.Appendf(nil,
		`{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json","config":{"digest":%q,"size":0},"layers":[%s]}`,
		configDigest, strings.Join(layers, ","),
	)
}

// IndexFor builds a minimal OCI image index / manifest list referencing the
// given child manifest digests.
func IndexFor(childDigests ...string) []byte {
	var entries []string
	for _, d := range childDigests {
		entries = append(entries, fmt.Sprintf(`{"digest":%q,"size":0,"mediaType":"application/vnd.oci.image.manifest.v1+json"}`, d))
	}
	return fmt.Appendf(nil,
		`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[%s]}`,
		strings.Join(entries, ","),
	)
}

// gcBackend mirrors the GC helper methods implemented by every real backend but
// absent from storage.Backend (they're reached by type assertion in admin/server).
type gcBackend interface {
	AllBlobs() ([]string, error)
	BlobSize(digest string) (int64, error)
	ReferencedBlobs() (map[string]struct{}, error)
	RemoveBlob(digest string) error
}

// RunBackendContract exercises the full storage.Backend interface against a
// fresh backend per subtest. newBackend must return an empty, isolated store.
func RunBackendContract(t *testing.T, newBackend func(t *testing.T) storage.Backend) {
	t.Run("BlobRoundTrip", func(t *testing.T) {
		b := newBackend(t)
		content := []byte("hello blob")
		dgst := Digest(content)

		if ok, err := b.BlobExists(dgst); err != nil || ok {
			t.Fatalf("BlobExists before put = (%v, %v), want (false, nil)", ok, err)
		}
		if err := b.PutBlob(dgst, bytes.NewReader(content), int64(len(content))); err != nil {
			t.Fatalf("PutBlob: %v", err)
		}
		if ok, err := b.BlobExists(dgst); err != nil || !ok {
			t.Fatalf("BlobExists after put = (%v, %v), want (true, nil)", ok, err)
		}
		rc, size, err := b.GetBlob(dgst)
		if err != nil {
			t.Fatalf("GetBlob: %v", err)
		}
		defer func() { _ = rc.Close() }()
		got, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read blob: %v", err)
		}
		if !bytes.Equal(got, content) {
			t.Errorf("blob content = %q, want %q", got, content)
		}
		if size != int64(len(content)) {
			t.Errorf("blob size = %d, want %d", size, len(content))
		}
	})

	t.Run("BlobDigestMismatchRejected", func(t *testing.T) {
		b := newBackend(t)
		content := []byte("actual content")
		wrong := Digest([]byte("other content"))
		if err := b.PutBlob(wrong, bytes.NewReader(content), int64(len(content))); err == nil {
			t.Fatal("PutBlob with wrong digest succeeded, want error")
		}
		if ok, _ := b.BlobExists(wrong); ok {
			t.Error("mismatched blob was persisted")
		}
	})

	t.Run("BlobDelete", func(t *testing.T) {
		b := newBackend(t)
		content := []byte("to delete")
		dgst := Digest(content)
		if err := b.PutBlob(dgst, bytes.NewReader(content), int64(len(content))); err != nil {
			t.Fatalf("PutBlob: %v", err)
		}
		if err := b.DeleteBlob(dgst); err != nil {
			t.Fatalf("DeleteBlob: %v", err)
		}
		if ok, _ := b.BlobExists(dgst); ok {
			t.Error("blob still exists after delete")
		}
	})

	t.Run("ChunkedUpload", func(t *testing.T) {
		b := newBackend(t)
		part1, part2 := []byte("first-half|"), []byte("second-half")
		full := append(append([]byte{}, part1...), part2...)
		dgst := Digest(full)

		const id = "upload-test-uuid"
		if err := b.InitUpload(id); err != nil {
			t.Fatalf("InitUpload: %v", err)
		}
		if err := b.AppendUpload(id, bytes.NewReader(part1)); err != nil {
			t.Fatalf("AppendUpload part1: %v", err)
		}
		if n, err := b.GetUploadSize(id); err != nil || n != int64(len(part1)) {
			t.Fatalf("GetUploadSize after part1 = (%d, %v), want (%d, nil)", n, err, len(part1))
		}
		if err := b.AppendUpload(id, bytes.NewReader(part2)); err != nil {
			t.Fatalf("AppendUpload part2: %v", err)
		}
		if err := b.CommitUpload(id, dgst); err != nil {
			t.Fatalf("CommitUpload: %v", err)
		}
		rc, _, err := b.GetBlob(dgst)
		if err != nil {
			t.Fatalf("GetBlob after commit: %v", err)
		}
		defer func() { _ = rc.Close() }()
		got, _ := io.ReadAll(rc)
		if !bytes.Equal(got, full) {
			t.Errorf("committed blob = %q, want %q", got, full)
		}
	})

	t.Run("CommitUploadDigestMismatch", func(t *testing.T) {
		b := newBackend(t)
		const id = "upload-mismatch-uuid"
		if err := b.InitUpload(id); err != nil {
			t.Fatalf("InitUpload: %v", err)
		}
		if err := b.AppendUpload(id, bytes.NewReader([]byte("data"))); err != nil {
			t.Fatalf("AppendUpload: %v", err)
		}
		wrong := Digest([]byte("not the data"))
		if err := b.CommitUpload(id, wrong); err == nil {
			t.Fatal("CommitUpload with wrong digest succeeded, want error")
		}
		if ok, _ := b.BlobExists(wrong); ok {
			t.Error("mismatched upload was committed as blob")
		}
	})

	t.Run("DeleteUpload", func(t *testing.T) {
		b := newBackend(t)
		const id = "upload-abandoned-uuid"
		if err := b.InitUpload(id); err != nil {
			t.Fatalf("InitUpload: %v", err)
		}
		if err := b.DeleteUpload(id); err != nil {
			t.Fatalf("DeleteUpload: %v", err)
		}
		if _, err := b.GetUploadSize(id); err == nil {
			t.Error("GetUploadSize succeeded after DeleteUpload, want error")
		}
	})

	t.Run("ManifestByTagAndDigest", func(t *testing.T) {
		b := newBackend(t)
		const name = "team/app"
		manifest := ManifestFor(Digest([]byte("cfg")), Digest([]byte("layer")))
		dgst := Digest(manifest)

		if err := b.PutManifest(name, "v1", dgst, manifest); err != nil {
			t.Fatalf("PutManifest: %v", err)
		}
		for _, ref := range []string{"v1", dgst} {
			content, gotDigest, err := b.GetManifest(name, ref)
			if err != nil {
				t.Fatalf("GetManifest(%q): %v", ref, err)
			}
			if !bytes.Equal(content, manifest) {
				t.Errorf("GetManifest(%q) content mismatch", ref)
			}
			if gotDigest != dgst {
				t.Errorf("GetManifest(%q) digest = %q, want %q", ref, gotDigest, dgst)
			}
			if ok, err := b.ManifestExists(name, ref); err != nil || !ok {
				t.Errorf("ManifestExists(%q) = (%v, %v), want (true, nil)", ref, ok, err)
			}
		}
		if _, _, err := b.GetManifest(name, "missing-tag"); err == nil {
			t.Error("GetManifest of unknown tag succeeded, want error")
		}
	})

	t.Run("CatalogAndTags", func(t *testing.T) {
		b := newBackend(t)
		manifest := ManifestFor(Digest([]byte("c")))
		dgst := Digest(manifest)
		for _, repo := range []string{"alpha", "team/nested/app"} {
			if err := b.PutManifest(repo, "latest", dgst, manifest); err != nil {
				t.Fatalf("PutManifest(%q): %v", repo, err)
			}
		}
		if err := b.PutManifest("alpha", "v2", dgst, manifest); err != nil {
			t.Fatalf("PutManifest(alpha, v2): %v", err)
		}

		repos, err := b.ListRepositories()
		if err != nil {
			t.Fatalf("ListRepositories: %v", err)
		}
		for _, want := range []string{"alpha", "team/nested/app"} {
			if !slices.Contains(repos, want) {
				t.Errorf("ListRepositories = %v, missing %q", repos, want)
			}
		}
		tags, err := b.ListTags("alpha")
		if err != nil {
			t.Fatalf("ListTags: %v", err)
		}
		slices.Sort(tags)
		if !slices.Equal(tags, []string{"latest", "v2"}) {
			t.Errorf("ListTags(alpha) = %v, want [latest v2]", tags)
		}
		if tags, err := b.ListTags("unknown-repo"); err != nil || len(tags) != 0 {
			t.Errorf("ListTags(unknown) = (%v, %v), want empty and nil error", tags, err)
		}
		if at, err := b.TagPushedAt("alpha", "latest"); err != nil || at.IsZero() {
			t.Errorf("TagPushedAt = (%v, %v), want non-zero time", at, err)
		}
	})

	t.Run("DeleteManifestRemovesTags", func(t *testing.T) {
		b := newBackend(t)
		const name = "delete/me"
		m1 := ManifestFor(Digest([]byte("cfg-1")))
		m2 := ManifestFor(Digest([]byte("cfg-2")))
		d1, d2 := Digest(m1), Digest(m2)
		if err := b.PutManifest(name, "old", d1, m1); err != nil {
			t.Fatalf("PutManifest old: %v", err)
		}
		if err := b.PutManifest(name, "new", d2, m2); err != nil {
			t.Fatalf("PutManifest new: %v", err)
		}

		if err := b.DeleteManifest(name, d1); err != nil {
			t.Fatalf("DeleteManifest: %v", err)
		}
		tags, err := b.ListTags(name)
		if err != nil {
			t.Fatalf("ListTags: %v", err)
		}
		if slices.Contains(tags, "old") {
			t.Errorf("tag 'old' still present after deleting its manifest: %v", tags)
		}
		if !slices.Contains(tags, "new") {
			t.Errorf("tag 'new' disappeared: %v", tags)
		}
	})

	t.Run("DeleteRepository", func(t *testing.T) {
		b := newBackend(t)
		manifest := ManifestFor(Digest([]byte("c")))
		if err := b.PutManifest("gone/soon", "v1", Digest(manifest), manifest); err != nil {
			t.Fatalf("PutManifest: %v", err)
		}
		if err := b.DeleteRepository("gone/soon"); err != nil {
			t.Fatalf("DeleteRepository: %v", err)
		}
		repos, _ := b.ListRepositories()
		if slices.Contains(repos, "gone/soon") {
			t.Errorf("repository still listed after delete: %v", repos)
		}
		if err := b.DeleteRepository("never/existed"); err == nil {
			t.Error("DeleteRepository of unknown repo succeeded, want error")
		}
	})

	// "team" and "team/app" are separate repositories even though one is a
	// path prefix of the other.
	t.Run("NestedRepositoriesAreIndependent", func(t *testing.T) {
		put := func(b storage.Backend, name, tag string) string {
			t.Helper()
			m := ManifestFor(Digest([]byte(name + tag)))
			if err := b.PutManifest(name, tag, Digest(m), m); err != nil {
				t.Fatalf("PutManifest: %v", err)
			}
			return Digest(m)
		}
		alive := func(b storage.Backend, after string) {
			t.Helper()
			if ok, _ := b.ManifestExists("team/app", "v1"); !ok {
				t.Errorf("team/app:v1 lost after %s", after)
			}
		}
		b := newBackend(t)
		dgst := put(b, "team", "v1")
		put(b, "team/app", "v1")
		if tags, err := b.ListTags("team"); err != nil || !slices.Equal(tags, []string{"v1"}) {
			t.Errorf("ListTags(team) = %v, %v", tags, err)
		}
		if err := b.DeleteManifest("team", dgst); err != nil {
			t.Fatal(err)
		}
		alive(b, "DeleteManifest(team)")
		if err := b.DeleteRepository("team"); err == nil {
			t.Error("DeleteRepository(team) succeeded, but only team/app is left")
		}
		alive(b, "DeleteRepository(team) with no such repository")
		put(b, "team", "v2")
		if err := b.DeleteRepository("team"); err != nil {
			t.Fatal(err)
		}
		alive(b, "DeleteRepository(team)")
	})

	t.Run("ManifestEditor", func(t *testing.T) {
		b := newBackend(t)
		ed, ok := b.(storage.ManifestEditor)
		if !ok {
			t.Skip("backend cannot edit tags and manifests separately")
		}
		m := ManifestFor(Digest([]byte("lib")))
		for _, tag := range []string{"1.0.0", "latest"} {
			if err := b.PutManifest("lib", tag, Digest(m), m); err != nil {
				t.Fatal(err)
			}
		}
		if err := ed.DeleteTag("lib", "latest"); err != nil {
			t.Fatal(err)
		}
		if ok, _ := b.ManifestExists("lib", "latest"); ok {
			t.Error("latest still there")
		}
		if ok, _ := b.ManifestExists("lib", "1.0.0"); !ok {
			t.Error("DeleteTag removed another tag of the same manifest")
		}
		m2 := ManifestFor(Digest([]byte("lib")), Digest([]byte("more")))
		if err := b.PutManifest("lib", "1.0.0", Digest(m2), m2); err != nil {
			t.Fatal(err)
		}
		if err := ed.DropManifest("lib", Digest(m)); err != nil {
			t.Fatal(err)
		}
		if ok, _ := b.ManifestExists("lib", Digest(m)); ok {
			t.Error("replaced manifest still there")
		}
		if raw, _, err := b.GetManifest("lib", "1.0.0"); err != nil || !bytes.Equal(raw, m2) {
			t.Errorf("1.0.0 = %s, %v", raw, err)
		}
	})

	t.Run("BlobsAreSeekable", func(t *testing.T) {
		b := newBackend(t)
		content := []byte("0123456789")
		if err := b.PutBlob(Digest(content), bytes.NewReader(content), int64(len(content))); err != nil {
			t.Fatal(err)
		}
		rc, _, err := b.GetBlob(Digest(content))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rc.Close() }()
		seeker, ok := rc.(io.ReadSeeker)
		if !ok {
			t.Fatal("blob is not seekable: interrupted pulls could not resume")
		}
		if end, err := seeker.Seek(0, io.SeekEnd); err != nil || end != 10 {
			t.Fatalf("Seek(end) = %d, %v", end, err)
		}
		if _, err := seeker.Seek(6, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if rest, err := io.ReadAll(seeker); err != nil || string(rest) != "6789" {
			t.Errorf("rest = %q, %v", rest, err)
		}
	})

	t.Run("DeletingAnImageDropsWhatIsAttachedToIt", func(t *testing.T) {
		b := newBackend(t)
		lister, ok := b.(storage.ManifestLister)
		if !ok {
			t.Skip("backend cannot list manifests")
		}
		put := func(ref string, m []byte) string {
			t.Helper()
			if ref == "" {
				ref = Digest(m)
			}
			if err := b.PutManifest("app", ref, Digest(m), m); err != nil {
				t.Fatal(err)
			}
			return Digest(m)
		}
		attachedTo := func(subject, layer string) []byte {
			return fmt.Appendf(nil, `{"schemaVersion":2,"config":{"digest":%q},"layers":[],"subject":{"digest":%q}}`, Digest([]byte(layer)), subject)
		}
		image := put("v1", ManifestFor(Digest([]byte("a"))))
		other := put("v2", ManifestFor(Digest([]byte("b"))))
		sbom := put("", attachedTo(image, "sbom"))
		put("", attachedTo(sbom, "signature of the sbom"))
		keptTagged := put("report", attachedTo(image, "report"))
		keptOther := put("", attachedTo(other, "sbom of v2"))

		if err := b.DeleteManifest("app", "v1"); err != nil {
			t.Fatal(err)
		}
		left, err := lister.ListManifests("app")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{other, keptTagged, keptOther}
		slices.Sort(left)
		slices.Sort(want)
		if !slices.Equal(left, want) {
			t.Errorf("manifests left = %v, want %v", left, want)
		}
	})

	t.Run("DeletingAnIndexKeepsItsTaggedChildren", func(t *testing.T) {
		b := newBackend(t)
		amd, arm := ManifestFor(Digest([]byte("amd"))), ManifestFor(Digest([]byte("arm")))
		index := IndexFor(Digest(amd), Digest(arm))
		for ref, m := range map[string][]byte{"v1-amd64": amd, Digest(arm): arm, "v1": index} {
			if err := b.PutManifest("app", ref, Digest(m), m); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.DeleteManifest("app", "v1"); err != nil {
			t.Fatal(err)
		}
		if ok, _ := b.ManifestExists("app", Digest(amd)); !ok {
			t.Error("the platform still tagged v1-amd64 is gone")
		}
		if ok, _ := b.ManifestExists("app", Digest(arm)); ok {
			t.Error("the untagged platform is still there")
		}
	})

	t.Run("Stats", func(t *testing.T) {
		b := newBackend(t)
		blob := []byte("some blob bytes")
		if err := b.PutBlob(Digest(blob), bytes.NewReader(blob), int64(len(blob))); err != nil {
			t.Fatalf("PutBlob: %v", err)
		}
		manifest := ManifestFor(Digest(blob))
		if err := b.PutManifest("stats/app", "v1", Digest(manifest), manifest); err != nil {
			t.Fatalf("PutManifest: %v", err)
		}
		// A library is stored as a repository too, but is not one to count.
		if err := b.PutManifest("pkg/maven/com/example/auth", "1.0.0", Digest(manifest), manifest); err != nil {
			t.Fatalf("PutManifest: %v", err)
		}
		stats, err := b.Stats()
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if stats.BlobCount != 1 {
			t.Errorf("BlobCount = %d, want 1", stats.BlobCount)
		}
		if stats.TotalSize != int64(len(blob)) {
			t.Errorf("TotalSize = %d, want %d", stats.TotalSize, len(blob))
		}
		if stats.RepoCount != 1 {
			t.Errorf("RepoCount = %d, want 1: libraries are not image repositories", stats.RepoCount)
		}
	})

	t.Run("GarbageCollectionSet", func(t *testing.T) {
		b := newBackend(t)
		gc, ok := b.(gcBackend)
		if !ok {
			t.Skip("backend does not implement GC helpers")
		}
		put := func(content []byte) string {
			t.Helper()
			d := Digest(content)
			if err := b.PutBlob(d, bytes.NewReader(content), int64(len(content))); err != nil {
				t.Fatalf("PutBlob: %v", err)
			}
			return d
		}
		cfg := put([]byte("gc-config"))
		layer := put([]byte("gc-layer"))
		orphan := put([]byte("gc-orphan"))

		m := ManifestFor(cfg, layer)
		if err := b.PutManifest("gc/app", "v1", Digest(m), m); err != nil {
			t.Fatalf("PutManifest: %v", err)
		}

		all, err := gc.AllBlobs()
		if err != nil {
			t.Fatalf("AllBlobs: %v", err)
		}
		if len(all) != 3 {
			t.Fatalf("AllBlobs = %d, want 3", len(all))
		}
		ref, err := gc.ReferencedBlobs()
		if err != nil {
			t.Fatalf("ReferencedBlobs: %v", err)
		}
		if _, ok := ref[cfg]; !ok {
			t.Errorf("config blob not marked referenced")
		}
		if _, ok := ref[layer]; !ok {
			t.Errorf("layer blob not marked referenced")
		}
		if _, ok := ref[orphan]; ok {
			t.Errorf("orphan blob was marked referenced")
		}
		if err := gc.RemoveBlob(orphan); err != nil {
			t.Fatalf("RemoveBlob: %v", err)
		}
		if ok, _ := b.BlobExists(orphan); ok {
			t.Errorf("orphan blob still present after RemoveBlob")
		}
	})

	t.Run("MultiArchDeleteFreesChildLayers", func(t *testing.T) {
		b := newBackend(t)
		gc, ok := b.(gcBackend)
		if !ok {
			t.Skip("backend does not implement GC helpers")
		}
		put := func(content []byte) string {
			t.Helper()
			d := Digest(content)
			if err := b.PutBlob(d, bytes.NewReader(content), int64(len(content))); err != nil {
				t.Fatalf("PutBlob: %v", err)
			}
			return d
		}
		const name = "gc/multi"
		amdCfg, amdLayer := put([]byte("amd-cfg")), put([]byte("amd-layer"))
		armCfg, armLayer := put([]byte("arm-cfg")), put([]byte("arm-layer"))

		amd := ManifestFor(amdCfg, amdLayer)
		arm := ManifestFor(armCfg, armLayer)
		if err := b.PutManifest(name, Digest(amd), Digest(amd), amd); err != nil {
			t.Fatalf("PutManifest amd: %v", err)
		}
		if err := b.PutManifest(name, Digest(arm), Digest(arm), arm); err != nil {
			t.Fatalf("PutManifest arm: %v", err)
		}
		index := IndexFor(Digest(amd), Digest(arm))
		if err := b.PutManifest(name, "latest", Digest(index), index); err != nil {
			t.Fatalf("PutManifest index: %v", err)
		}

		// All four child layers/configs must be referenced through the index.
		ref, err := gc.ReferencedBlobs()
		if err != nil {
			t.Fatalf("ReferencedBlobs: %v", err)
		}
		for _, d := range []string{amdCfg, amdLayer, armCfg, armLayer} {
			if _, ok := ref[d]; !ok {
				t.Fatalf("blob %s not referenced through the index", d)
			}
		}

		// Delete the tag; the child manifests must be pruned so GC reclaims
		// every layer.
		if err := b.DeleteManifest(name, Digest(index)); err != nil {
			t.Fatalf("DeleteManifest: %v", err)
		}
		ref, err = gc.ReferencedBlobs()
		if err != nil {
			t.Fatalf("ReferencedBlobs after delete: %v", err)
		}
		for _, d := range []string{amdCfg, amdLayer, armCfg, armLayer} {
			if _, ok := ref[d]; ok {
				t.Errorf("blob %s still referenced after deleting the multi-arch tag", d)
			}
		}
	})

	// A blob is shared by every image that references its digest. An upload
	// that claims an existing digest but carries other bytes (corrupted
	// client, interrupted transfer, or a malicious pusher) must fail without
	// touching the blob already stored.
	t.Run("BadReuploadKeepsExistingBlob", func(t *testing.T) {
		b := newBackend(t)
		content := []byte("layer shared by many images")
		dgst := Digest(content)
		if err := b.PutBlob(dgst, bytes.NewReader(content), int64(len(content))); err != nil {
			t.Fatalf("PutBlob: %v", err)
		}

		assertIntact := func(step string) {
			t.Helper()
			rc, _, err := b.GetBlob(dgst)
			if err != nil {
				t.Fatalf("%s: existing blob is gone: %v", step, err)
			}
			got, _ := io.ReadAll(rc)
			_ = rc.Close()
			if !bytes.Equal(got, content) {
				t.Fatalf("%s: existing blob was altered: %q", step, got)
			}
		}

		bogus := []byte("not the same bytes")
		if err := b.PutBlob(dgst, bytes.NewReader(bogus), int64(len(bogus))); err == nil {
			t.Fatal("PutBlob with mismatching content succeeded")
		}
		assertIntact("after bad monolithic upload")

		const id = "baduploadsession"
		if err := b.InitUpload(id); err != nil {
			t.Fatalf("InitUpload: %v", err)
		}
		if err := b.AppendUpload(id, bytes.NewReader(bogus)); err != nil {
			t.Fatalf("AppendUpload: %v", err)
		}
		if err := b.CommitUpload(id, dgst); err == nil {
			t.Fatal("CommitUpload with mismatching content succeeded")
		}
		assertIntact("after bad chunked upload")

		// Re-uploading the right bytes is a no-op that still succeeds.
		if err := b.PutBlob(dgst, bytes.NewReader(content), int64(len(content))); err != nil {
			t.Fatalf("idempotent PutBlob: %v", err)
		}
		assertIntact("after idempotent re-upload")
	})

	// Names, tags, digests and upload ids become paths / object keys. None of
	// them may carry a traversal sequence into the backend.
	t.Run("RejectsUnsafeIdentifiers", func(t *testing.T) {
		b := newBackend(t)
		manifest := ManifestFor(Digest([]byte("cfg")), Digest([]byte("layer")))
		dgst := Digest(manifest)

		for _, name := range []string{"..", "../escape", "team-a/../team-b", "/abs", "a//b", `a\b`, ""} {
			if err := b.PutManifest(name, "latest", dgst, manifest); err == nil {
				t.Errorf("PutManifest accepted repository name %q", name)
			}
			if _, _, err := b.GetManifest(name, "latest"); err == nil {
				t.Errorf("GetManifest accepted repository name %q", name)
			}
			if err := b.DeleteRepository(name); err == nil {
				t.Errorf("DeleteRepository accepted repository name %q", name)
			}
		}
		for _, ref := range []string{"..", "../x", "a/b", `a\b`, "sha256:../../x", "sha256:abc", ""} {
			if err := b.PutManifest("safe/repo", ref, dgst, manifest); err == nil {
				t.Errorf("PutManifest accepted reference %q", ref)
			}
			if err := b.DeleteManifest("safe/repo", ref); err == nil {
				t.Errorf("DeleteManifest accepted reference %q", ref)
			}
		}
		for _, digest := range []string{"sha256:a", "sha256:../../../etc/passwd", "../../x", ""} {
			if err := b.PutBlob(digest, strings.NewReader("x"), 1); err == nil {
				t.Errorf("PutBlob accepted digest %q", digest)
			}
			if _, _, err := b.GetBlob(digest); err == nil {
				t.Errorf("GetBlob accepted digest %q", digest)
			}
			if ok, _ := b.BlobExists(digest); ok {
				t.Errorf("BlobExists(%q) = true", digest)
			}
		}
		for _, id := range []string{"..", "../x", "a/b", `a\b`, ""} {
			if err := b.InitUpload(id); err == nil {
				t.Errorf("InitUpload accepted id %q", id)
			}
			if err := b.DeleteUpload(id); err == nil {
				t.Errorf("DeleteUpload accepted id %q", id)
			}
		}
	})
}
