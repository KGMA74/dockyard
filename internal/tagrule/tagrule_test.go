package tagrule

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"dockyard/internal/storage"
	"dockyard/internal/storage/storagetest"
	"dockyard/internal/store"
)

func newRules(t *testing.T) (*Rules, storage.Backend) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	backend, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateTagRule("team/*", "v*"); err != nil {
		t.Fatal(err)
	}
	return New(db, backend), backend
}

func TestGuard(t *testing.T) {
	r, b := newRules(t)
	push := func(repo, tag, layer string) error {
		m := storagetest.ManifestFor(storagetest.Digest([]byte(layer)))
		release, err := r.Guard(repo, tag, storagetest.Digest(m))
		if err != nil {
			return err
		}
		defer release()
		return b.PutManifest(repo, tag, storagetest.Digest(m), m)
	}
	signature := "sha256-" + strings.Repeat("a", 64)
	if _, err := r.db.CreateTagRule("strict/*", "*"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		repo, tag, layer string
		refused          bool
	}{
		{"team/app", "v1", "a", false},
		{"team/app", "v1", "a", false}, // same image again
		{"team/app", "v1", "b", true},
		{"team/app", "latest", "a", false},
		{"team/app", "latest", "b", false},
		{"other/app", "v1", "a", false},
		{"other/app", "v1", "b", false},
		{"strict/app", signature, "a", false},
		{"strict/app", signature, "b", false}, // a second signature
		{"strict/app", signature + ".sig", "a", false},
		{"strict/app", signature + ".sig", "b", false},
	} {
		if err := push(tc.repo, tc.tag, tc.layer); errors.Is(err, ErrImmutable) != tc.refused || (err != nil && !tc.refused) {
			t.Errorf("%s:%s = %s: %v, refused should be %v", tc.repo, tc.tag, tc.layer, err, tc.refused)
		}
	}

	// Many pushes of one new tag: exactly one wins.
	var won atomic.Int32
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if push("team/app", "v2", string(rune('a'+i))) == nil {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Errorf("%d concurrent pushes of a new immutable tag succeeded, want 1", won.Load())
	}
}
