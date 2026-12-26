package admin

import (
	"fmt"
	"testing"

	"dockyard/internal/storage"
	"dockyard/internal/storage/storagetest"
)

func sizedManifest(config string, configSize int64, layers map[string]int64) []byte {
	list := ""
	for digest, size := range layers {
		if list != "" {
			list += ","
		}
		list += fmt.Sprintf(`{"digest":%q,"size":%d}`, digest, size)
	}
	return fmt.Appendf(nil, `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":%q,"size":%d},"layers":[%s]}`,
		config, configSize, list)
}

// A multi-platform tag holds no layer itself: its size is its platforms',
// a layer they share counted once.
func TestTopRepositoriesSizeMultiPlatformImages(t *testing.T) {
	backend, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := func(s string) string { return storagetest.Digest([]byte(s)) }
	amd := sizedManifest(d("cfg-amd"), 10, map[string]int64{d("base"): 50, d("amd"): 100})
	arm := sizedManifest(d("cfg-arm"), 10, map[string]int64{d("base"): 50, d("arm"): 200})
	index := storagetest.IndexFor(storagetest.Digest(amd), storagetest.Digest(arm))
	for _, m := range [][]byte{amd, arm} {
		if err := backend.PutManifest("team/web", storagetest.Digest(m), storagetest.Digest(m), m); err != nil {
			t.Fatal(err)
		}
	}
	for _, tag := range []string{"latest", "1.0"} {
		if err := backend.PutManifest("team/web", tag, storagetest.Digest(index), index); err != nil {
			t.Fatal(err)
		}
	}
	// A library is not an image repository.
	if err := backend.PutManifest("pkg/npm/plain/x", "1.0.0", storagetest.Digest(amd), amd); err != nil {
		t.Fatal(err)
	}

	top, err := NewInsights(backend, nil).topRepositories(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 1 || top[0].Name != "team/web" || top[0].SizeBytes != 370 || top[0].Tags != 2 {
		t.Fatalf("top = %+v, want team/web at 370 bytes (10+10 configs, 50 shared, 100, 200)", top)
	}
}
