package v2

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"dockyard/internal/auth"
	"dockyard/internal/storage"
	"dockyard/internal/storage/storagetest"
	"dockyard/internal/store"
)

func request(t *testing.T, method, url string, body []byte, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func want(t *testing.T, what string, resp *http.Response, status int) {
	t.Helper()
	if resp.StatusCode != status {
		t.Fatalf("%s: status = %d, want %d", what, resp.StatusCode, status)
	}
}

func TestInterruptedPullResumes(t *testing.T) {
	srv, _ := newTestServer(t)
	digest := pushBlobMonolithic(t, srv.URL, "app", []byte("0123456789"))
	url := srv.URL + "/v2/app/blobs/" + digest

	resp, body := request(t, "GET", url, nil, map[string]string{"Range": "bytes=4-"})
	want(t, "resume", resp, http.StatusPartialContent)
	if body != "456789" || resp.Header.Get("Content-Range") != "bytes 4-9/10" {
		t.Errorf("resume = %q (%s)", body, resp.Header.Get("Content-Range"))
	}
	resp, _ = request(t, "GET", url, nil, map[string]string{"Range": "bytes=20-"})
	want(t, "range past the end", resp, http.StatusRequestedRangeNotSatisfiable)
	resp, _ = request(t, "HEAD", url, nil, nil)
	want(t, "head", resp, http.StatusOK)
	if resp.ContentLength != 10 || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Errorf("head: length %d, Accept-Ranges %q", resp.ContentLength, resp.Header.Get("Accept-Ranges"))
	}
}

func TestInterruptedPushResumes(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, _ := request(t, "POST", srv.URL+"/v2/app/blobs/uploads/", nil, nil)
	want(t, "start", resp, http.StatusAccepted)
	upload := srv.URL + resp.Header.Get("Location")

	resp, _ = request(t, "PATCH", upload, []byte("hello "), map[string]string{"Content-Range": "0-5"})
	want(t, "first chunk", resp, http.StatusAccepted)
	// The same chunk again, as a client that lost the answer would send it.
	resp, _ = request(t, "PATCH", upload, []byte("hello "), map[string]string{"Content-Range": "0-5"})
	want(t, "chunk out of order", resp, http.StatusRequestedRangeNotSatisfiable)
	resp, _ = request(t, "GET", upload, nil, nil)
	want(t, "status", resp, http.StatusNoContent)
	if got := resp.Header.Get("Range"); got != "0-5" {
		t.Errorf("status Range = %q, want 0-5", got)
	}

	// Last chunk without an announced length (chunked transfer encoding).
	digest := storagetest.Digest([]byte("hello world"))
	req, _ := http.NewRequest("PUT", upload+"?digest="+digest, io.MultiReader(bytes.NewReader([]byte("world"))))
	last, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = last.Body.Close()
	want(t, "last chunk", last, http.StatusCreated)

	resp, _ = request(t, "POST", srv.URL+"/v2/app/blobs/uploads/", nil, nil)
	upload = srv.URL + resp.Header.Get("Location")
	resp, _ = request(t, "DELETE", upload, nil, nil)
	want(t, "cancel", resp, http.StatusNoContent)
	resp, _ = request(t, "GET", upload, nil, nil)
	want(t, "status of a cancelled upload", resp, http.StatusNotFound)
}

func TestListingsArePaginated(t *testing.T) {
	srv, _ := newTestServer(t)
	config := pushBlobMonolithic(t, srv.URL, "app", []byte("{}"))
	for _, tag := range []string{"v3", "v1", "v2"} {
		resp, _ := request(t, "PUT", srv.URL+"/v2/app/manifests/"+tag, storagetest.ManifestFor(config), nil)
		want(t, "push", resp, http.StatusCreated)
	}
	var seen []string
	next := "/v2/app/tags/list?n=2"
	for next != "" {
		resp, body := request(t, "GET", srv.URL+next, nil, nil)
		want(t, next, resp, http.StatusOK)
		var list struct{ Tags []string }
		if err := json.Unmarshal([]byte(body), &list); err != nil {
			t.Fatal(err)
		}
		seen = append(seen, list.Tags...)
		var link string
		if _, err := fmt.Sscanf(resp.Header.Get("Link"), "<%s rel=\"next\"", &link); err != nil {
			next = ""
		} else {
			next = link[:len(link)-2]
		}
	}
	if !slices.Equal(seen, []string{"v1", "v2", "v3"}) {
		t.Errorf("pages = %v", seen)
	}
	resp, _ := request(t, "GET", srv.URL+"/v2/app/tags/list?n=x", nil, nil)
	want(t, "bad n", resp, http.StatusBadRequest)
	resp, _ = request(t, "GET", srv.URL+"/v2/app/manifests/.impossible", nil, nil)
	want(t, "read an impossible tag", resp, http.StatusNotFound)
	resp, _ = request(t, "PUT", srv.URL+"/v2/app/manifests/.impossible", []byte("{}"), nil)
	want(t, "push an impossible tag", resp, http.StatusBadRequest)
	resp, _ = request(t, "GET", srv.URL+"/v2/nothing/tags/list", nil, nil)
	want(t, "unknown repository", resp, http.StatusNotFound)
}

func TestReferrers(t *testing.T) {
	srv, _ := newTestServer(t)
	config := pushBlobMonolithic(t, srv.URL, "app", []byte("{}"))
	image := storagetest.ManifestFor(config)
	subject := storagetest.Digest(image)
	list := func(query string) []descriptor {
		t.Helper()
		resp, body := request(t, "GET", srv.URL+"/v2/app/referrers/"+subject+query, nil, nil)
		want(t, "referrers", resp, http.StatusOK)
		if ct := resp.Header.Get("Content-Type"); ct != ociIndex {
			t.Errorf("Content-Type = %q", ct)
		}
		var index struct{ Manifests []descriptor }
		if err := json.Unmarshal([]byte(body), &index); err != nil || index.Manifests == nil {
			t.Fatalf("not an index: %v %s", err, body)
		}
		return index.Manifests
	}
	if got := list(""); len(got) != 0 {
		t.Fatalf("referrers of an unknown manifest = %v", got)
	}
	resp, _ := request(t, "PUT", srv.URL+"/v2/app/manifests/v1", image, nil)
	want(t, "push image", resp, http.StatusCreated)

	attach := func(kind string) string {
		m := fmt.Appendf(nil, `{"schemaVersion":2,"mediaType":%q,"artifactType":%q,"config":{"digest":%q},"layers":[],"subject":{"digest":%q},"annotations":{"k":"v"}}`,
			ociManifest, kind, config, subject)
		digest := storagetest.Digest(m)
		resp, _ := request(t, "PUT", srv.URL+"/v2/app/manifests/"+digest, m, nil)
		want(t, "attach", resp, http.StatusCreated)
		if resp.Header.Get("OCI-Subject") != subject {
			t.Errorf("OCI-Subject = %q", resp.Header.Get("OCI-Subject"))
		}
		return digest
	}
	sbom := attach("application/sbom")
	attach("application/signature")
	if got := list(""); len(got) != 2 {
		t.Fatalf("referrers = %v, want 2", got)
	}
	got := list("?artifactType=application/sbom")
	if len(got) != 1 || got[0].Digest != sbom || got[0].Annotations["k"] != "v" || got[0].MediaType != ociManifest {
		t.Errorf("filtered referrers = %+v", got)
	}

	resp, _ = request(t, "DELETE", srv.URL+"/v2/app/manifests/"+subject, nil, nil)
	want(t, "delete image", resp, http.StatusAccepted)
	if got := list(""); len(got) != 0 {
		t.Errorf("referrers left after the image was deleted: %v", got)
	}
}

func TestMountNeedsAccessToTheSource(t *testing.T) {
	backend, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	layer := []byte("shared layer")
	digest := storagetest.Digest(layer)
	if err := backend.PutBlob(digest, bytes.NewReader(layer), int64(len(layer))); err != nil {
		t.Fatal(err)
	}
	h := New(backend, nil, nil, nil)
	for _, tc := range []struct {
		name     string
		patterns []string
		from     string
		digest   string
		status   int
	}{
		{"readable source", []string{"team-a/*", "base/*"}, "base/os", digest, http.StatusCreated},
		{"source of another team", []string{"team-a/*"}, "team-b/app", digest, http.StatusAccepted},
		{"library", nil, "pkg/npm/plain/x", digest, http.StatusAccepted},
		{"no source", nil, "", digest, http.StatusAccepted},
		{"unknown layer", nil, "base/os", storagetest.Digest([]byte("other")), http.StatusAccepted},
	} {
		r := httptest.NewRequest("POST", "/v2/team-a/app/blobs/uploads/?mount="+tc.digest+"&from="+tc.from, nil)
		r = auth.WithPrincipal(r, auth.Principal{Username: "ci", Role: store.RolePusher, RepoPatterns: tc.patterns})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s: status = %d, want %d", tc.name, w.Code, tc.status)
		}
	}
}
