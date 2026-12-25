package upstream

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"dockyard/internal/pypi"
)

func newPypiCache(t *testing.T) (*Cache, *atomic.Bool) {
	t.Helper()
	down := &atomic.Bool{}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		file := func(name, content string) map[string]any {
			return map[string]any{"filename": name, "url": srv.URL + "/packages/ab/" + name, "requires-python": ">=3.8",
				"hashes":        map[string]string{"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(content)))},
				"core-metadata": map[string]string{"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte("Name: requests")))}, "yanked": false}
		}
		switch r.URL.Path {
		case "/simple/requests/":
			w.Header().Set("Content-Type", pypi.JSONType)
			_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]string{"api-version": "1.4"}, "name": "requests", "versions": []string{"2.0"},
				"files": []any{file("requests-2.0-py3-none-any.whl", "wheel"), file("requests-2.0.tar.gz", "what was announced")}})
		case "/simple/html-only/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html>")
		case "/packages/ab/requests-2.0-py3-none-any.whl":
			_, _ = io.WriteString(w, "wheel")
		case "/packages/ab/requests-2.0-py3-none-any.whl.metadata":
			_, _ = io.WriteString(w, "Name: requests")
		case "/packages/ab/requests-2.0.tar.gz":
			_, _ = io.WriteString(w, "something else")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{Pypi: srv.URL, PublicURL: "https://dy.test", Dir: t.TempDir(), MaxBytes: 1 << 20,
		IsPrivate: func(format, name string) (bool, error) { return format == "pypi" && name == "my-lib", nil }})
	if err != nil {
		t.Fatal(err)
	}
	return c, down
}

func TestPypiCache(t *testing.T) {
	c, down := newPypiCache(t)
	const wheel = "/cache/pypi/files/requests/requests-2.0-py3-none-any.whl"
	code, body := get(c, "/cache/pypi/simple/Requests/", "Accept", pypi.JSONType)
	if code != 200 || !strings.Contains(body, `"url":"https://dy.test`+wheel+`"`) || strings.Contains(body, "/packages/ab") {
		t.Errorf("page = %d %s", code, body)
	}
	if code, body := get(c, "/cache/pypi/simple/requests/"); code != 200 || !strings.Contains(body, `data-core-metadata="sha256=`) || strings.Contains(body, "data-yanked") {
		t.Errorf("html = %d %s", code, body)
	}
	if code, body := get(c, wheel); code != 200 || body != "wheel" {
		t.Errorf("wheel = %d %q", code, body)
	}
	if code, body := get(c, wheel+".metadata"); code != 200 || body != "Name: requests" {
		t.Errorf("metadata = %d %q", code, body)
	}
	for path, want := range map[string]int{
		"/cache/pypi/files/requests/requests-2.0.tar.gz": 502, // not the announced content
		"/cache/pypi/files/requests/unknown-1.0.tar.gz":  404,
		"/cache/pypi/simple/unknown/":                    404,
		"/cache/pypi/simple/html-only/":                  502,
		"/cache/pypi/simple/My_Lib/":                     403, // private: any spelling
		"/cache/pypi/files/my.lib/my_lib-9.tar.gz":       403,
		"/cache/pypi/simple/%2e%2e/":                     404,
		"/cache/pypi/simple/":                            404,
		"/cache/pypi/files/requests/%2e%2e%2fx":          404,
		"/cache/npm/lodash":                              404, // not configured
	} {
		if code, body := get(c, path); code != want {
			t.Errorf("%s = %d, want %d: %s", path, code, want, body)
		}
	}
	down.Store(true)
	if code, _ := get(c, wheel); code != 200 {
		t.Errorf("cached wheel with PyPI down = %d", code)
	}
}
