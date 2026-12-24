package upstream

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakePublic struct {
	*httptest.Server
	hits atomic.Int32
	down atomic.Bool
}

func newCache(t *testing.T) (*Cache, *fakePublic) {
	t.Helper()
	p := &fakePublic{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hits.Add(1)
		if p.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/org/slf4j/slf4j-api/2.0.0/slf4j-api-2.0.0.jar", "/lodash/-/lodash-4.17.21.tgz":
			time.Sleep(20 * time.Millisecond)
			_, _ = io.WriteString(w, "content of "+r.URL.Path)
		case "/org/slf4j/slf4j-api/maven-metadata.xml":
			_, _ = io.WriteString(w, "<metadata/>")
		case "/lodash", "/@babel/core":
			_, _ = io.WriteString(w, `{"dist":{"tarball":"`+p.URL+`/lodash/-/lodash-4.17.21.tgz"},"accept":"`+r.Header.Get("Accept")+`"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(p.Close)
	c, err := New(Config{Maven: p.URL, Npm: p.URL, PublicURL: "https://dy.test", Dir: t.TempDir(), MaxBytes: 1 << 20,
		IsPrivate: func(format, name string) (bool, error) { return strings.HasPrefix(name, "@mine/"), nil }})
	if err != nil {
		t.Fatal(err)
	}
	return c, p
}

func get(c *Cache, path string, headers ...string) (int, string) {
	r := httptest.NewRequest("GET", path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

const jar = "/cache/maven/org/slf4j/slf4j-api/2.0.0/slf4j-api-2.0.0.jar"

func TestFilesAreDownloadedOnce(t *testing.T) {
	c, p := newCache(t)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if code, body := get(c, jar); code != 200 || !strings.HasPrefix(body, "content of") {
				t.Errorf("jar = %d %q", code, body)
			}
		})
	}
	wg.Wait()
	if n := p.hits.Load(); n != 1 {
		t.Errorf("%d downloads for one file, want 1", n)
	}
	p.down.Store(true)
	if code, _ := get(c, jar); code != 200 {
		t.Errorf("cached file with the public registry down = %d", code)
	}
	if code, _ := get(c, "/cache/npm/lodash"); code != http.StatusBadGateway {
		t.Errorf("unknown list with the public registry down = %d, want 502", code)
	}
}

func TestListsAreRefreshedAndServedStale(t *testing.T) {
	c, p := newCache(t)
	const list = "/cache/maven/org/slf4j/slf4j-api/maven-metadata.xml"
	get(c, list)
	get(c, list)
	if n := p.hits.Load(); n != 1 {
		t.Errorf("fresh list asked %d times", n)
	}
	req, _ := c.parse(httptest.NewRequest("GET", list, nil))
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(c.file(req), old, old); err != nil {
		t.Fatal(err)
	}
	p.down.Store(true)
	if code, body := get(c, list); code != 200 || body != "<metadata/>" {
		t.Errorf("stale list = %d %q", code, body)
	}
	if n := p.hits.Load(); n != 2 {
		t.Errorf("an old list was not checked again (%d requests)", n)
	}
}

func TestNpmListsPointBackHere(t *testing.T) {
	c, _ := newCache(t)
	code, body := get(c, "/cache/npm/@babel%2fcore", "Accept", npmBrief+"; q=1.0, application/json; q=0.8")
	if code != 200 || !strings.Contains(body, `"tarball":"https://dy.test/cache/npm/lodash/-/lodash-4.17.21.tgz"`) || !strings.Contains(body, npmBrief) {
		t.Errorf("list = %d %s", code, body)
	}
	if _, full := get(c, "/cache/npm/@babel/core"); strings.Contains(full, npmBrief) {
		t.Error("the full list was served from the abbreviated one")
	}
}

func TestRefusedRequests(t *testing.T) {
	c, p := newCache(t)
	for path, want := range map[string]int{
		"/cache/npm/@mine/auth":                          403,
		"/cache/npm/@mine/auth/-/auth-1.0.0.tgz":         403,
		"/cache/npm/-/v1/search":                         404,
		"/cache/npm/%2e%2e/secret":                       404,
		"/cache/maven/a/%2e%2e/%2e%2e/x/1/x-1.jar":       404,
		"/cache/maven/a/b":                               404,
		"/cache/other/a/b/c":                             404,
		"/cache/npm/lodash/-/%2e%2e%2f%2e%2e%2fetc.tgz":  404,
		"/cache/maven/org/x/y/1/y-1.jar?host=evil&x=//e": 404,
	} {
		if code, _ := get(c, path); code != want {
			t.Errorf("%s = %d, want %d", path, code, want)
		}
	}
	if n := p.hits.Load(); n != 1 { // the last one is well formed, just unknown
		t.Errorf("%d requests left for the public registry, want 1", n)
	}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("PUT", jar, nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT = %d", w.Code)
	}
}

func TestTrimDropsTheLeastRecentlyUsed(t *testing.T) {
	c, _ := newCache(t)
	get(c, jar)
	get(c, "/cache/npm/lodash/-/lodash-4.17.21.tgz")
	req, _ := c.parse(httptest.NewRequest("GET", jar, nil))
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(c.file(req), old, old); err != nil {
		t.Fatal(err)
	}
	c.cfg.MaxBytes = 60
	if freed, err := c.Trim(); err != nil || freed == 0 {
		t.Fatalf("Trim = %d, %v", freed, err)
	}
	if _, err := os.Stat(c.file(req)); !os.IsNotExist(err) {
		t.Error("the oldest file is still there")
	}
	left, _ := filepath.Glob(filepath.Join(c.cfg.Dir, "??", "*"))
	if len(left) != 1 {
		t.Errorf("%d files left, want 1", len(left))
	}
}
