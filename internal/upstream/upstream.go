// Package upstream serves public libraries (Maven Central, npmjs, PyPI) from a disk
// cache: builds go faster, and keep working when the public registry does not.
//
// Public libraries live at their own addresses, /cache/maven, /cache/npm and /cache/pypi,
// apart from the private ones. A build tool told to look for a private name
// at /maven or /npm can therefore never be handed a public package somebody
// published under the same name ("dependency confusion").
package upstream

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dockyard/internal/auth"
	"dockyard/internal/pypi"
)

const (
	// Prefix is where public libraries are served.
	Prefix = "/cache/"

	// listTTL is how long a list of versions is served before asking again.
	// Files never expire: a published version does not change.
	listTTL      = 10 * time.Minute
	fetchTimeout = 10 * time.Minute
	maxFileBytes = 2 << 30
	maxListBytes = 256 << 20
)

type Config struct {
	Maven, Npm, Pypi string // upstream addresses without trailing slash, "" = off
	PublicURL        string // address clients use, no trailing slash
	Dir              string
	MaxBytes         int64
	// IsPrivate tells whether a library of that name is published here, in
	// which case the public one is refused.
	IsPrivate func(format, name string) (bool, error)
}

type Cache struct {
	cfg    Config
	client *http.Client
	locks  sync.Map      // key → *sync.Mutex: one download per file
	lists  chan struct{} // npm lists are rewritten in memory

	// added counts what was downloaded since the last Trim: a busy day must
	// not fill the disk before the nightly run.
	added    atomic.Int64
	trimming atomic.Bool
}

// CheckURL validates an upstream address from the settings.
func CheckURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%q must be a plain http(s) address", raw)
	}
	return nil
}

func New(cfg Config) (*Cache, error) {
	if err := os.MkdirAll(filepath.Join(cfg.Dir, "tmp"), 0o755); err != nil {
		return nil, err
	}
	return &Cache{cfg: cfg, lists: make(chan struct{}, 4), client: &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("redirected from https to http")
			}
			return nil
		},
	}}, nil
}

// request is one parsed address.
type request struct {
	format string // "maven", "npm" or "pypi"
	name   string // group:artifact, or the npm or Python package
	remote string // address upstream
	list   bool   // a list of versions, which changes
	mime   string
	brief  bool   // npm's abbreviated list
	file   string // pypi: the file asked for, whose address is on the project's page
	sha256 string // expected checksum, when known
}

var (
	errNotFound = errors.New("not found")
	mavenPart   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]*$`)
	npmName     = regexp.MustCompile(`^(?:@[A-Za-z0-9_~-][A-Za-z0-9._~-]*/)?[A-Za-z0-9_~-][A-Za-z0-9._~-]*$`)
	npmTarball  = regexp.MustCompile(`^[A-Za-z0-9_~-][A-Za-z0-9._~+-]*\.tgz$`)
)

const npmBrief = "application/vnd.npm.install-v1+json"

func (c *Cache) parse(r *http.Request) (request, error) {
	rest := strings.TrimPrefix(r.URL.Path, Prefix)
	if p, ok := strings.CutPrefix(rest, "maven/"); ok && c.cfg.Maven != "" {
		parts := strings.Split(p, "/")
		if len(parts) < 3 || slices.ContainsFunc(parts, func(s string) bool { return !mavenPart.MatchString(s) }) {
			return request{}, errNotFound
		}
		file := parts[len(parts)-1]
		req := request{format: "maven", remote: c.cfg.Maven + "/" + p, mime: "application/octet-stream"}
		dirs := parts[:len(parts)-1]
		if strings.HasPrefix(file, "maven-metadata.xml") {
			req.list = true
		} else if dirs = dirs[:len(dirs)-1]; len(dirs) < 2 {
			return request{}, errNotFound
		}
		switch path.Ext(file) {
		case ".xml", ".pom":
			req.mime = "application/xml"
		case ".jar":
			req.mime = "application/java-archive"
		case ".sha1", ".md5", ".sha256", ".sha512", ".asc":
			req.mime = "text/plain"
		}
		req.name = strings.Join(dirs[:len(dirs)-1], ".") + ":" + dirs[len(dirs)-1]
		return req, nil
	}
	if p, ok := strings.CutPrefix(rest, "npm/"); ok && c.cfg.Npm != "" {
		name, file, isFile := strings.Cut(p, "/-/")
		if !npmName.MatchString(name) || (isFile && !npmTarball.MatchString(file)) {
			return request{}, errNotFound
		}
		if isFile {
			return request{format: "npm", name: name, remote: c.cfg.Npm + "/" + p, mime: "application/octet-stream"}, nil
		}
		req := request{format: "npm", name: name, list: true, mime: "application/json",
			remote: c.cfg.Npm + "/" + strings.Replace(name, "/", "%2f", 1)}
		if strings.Contains(r.Header.Get("Accept"), npmBrief) {
			req.brief, req.mime = true, npmBrief
		}
		return req, nil
	}
	if p, ok := strings.CutPrefix(rest, "pypi/"); ok && c.cfg.Pypi != "" {
		return c.parsePypi(p)
	}
	return request{}, errNotFound
}

// ServeHTTP must sit behind auth.Manager.AccountMiddleware.
func (c *Cache) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		auth.WritePackageError(w, http.StatusMethodNotAllowed, "this address only serves public libraries: publish to /maven, /npm or /pypi")
		return
	}
	req, err := c.parse(r)
	if err != nil {
		auth.WritePackageError(w, http.StatusNotFound, "not found")
		return
	}
	private, err := c.cfg.IsPrivate(req.format, req.name)
	if err != nil {
		slog.Error("library cache: lookup failed", "name", req.name, "err", err)
		auth.WritePackageError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if private {
		auth.WritePackageError(w, http.StatusForbidden,
			fmt.Sprintf("%s is a private library of this server: get it from /%s, not from the public cache", req.name, req.format))
		return
	}
	var f *os.File
	switch {
	case req.format == "pypi" && req.list:
		if err = c.servePypiPage(w, r, req.name); err == nil {
			return
		}
	case req.format == "pypi":
		if err = c.locatePypi(&req); err == nil {
			f, err = c.open(req)
		}
	default:
		f, err = c.open(req)
	}
	switch {
	case errors.Is(err, errNotFound):
		auth.WritePackageError(w, http.StatusNotFound, "not found")
		return
	case err != nil:
		slog.Warn("library cache: download failed", "name", req.name, "url", req.remote, "err", err)
		auth.WritePackageError(w, http.StatusBadGateway, "the public registry did not answer")
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", req.mime)
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (c *Cache) file(req request) string {
	key := req.remote
	if req.format == "npm" && req.list {
		key += fmt.Sprint("|", c.cfg.PublicURL, "|", req.brief)
	}
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:])
	return filepath.Join(c.cfg.Dir, name[:2], name)
}

// open returns the cached file, downloading it first if needed.
func (c *Cache) open(req request) (*os.File, error) {
	dst := c.file(req)
	lock, _ := c.locks.LoadOrStore(dst, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	info, err := os.Stat(dst)
	cached := err == nil
	if cached && (!req.list || time.Since(info.ModTime()) < listTTL) {
		if !req.list {
			now := time.Now()
			_ = os.Chtimes(dst, now, now) // Trim drops what was not used lately
		}
		return os.Open(dst)
	}
	if err := c.download(req, dst); err != nil {
		if cached && !errors.Is(err, errNotFound) {
			slog.Warn("library cache: public registry unavailable, serving the last known list", "url", req.remote, "err", err)
			return os.Open(dst)
		}
		return nil, err
	}
	return os.Open(dst)
}

func (c *Cache) download(req request, dst string) error {
	// Not the client's context: others may be waiting for the same file.
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	out, err := http.NewRequestWithContext(ctx, http.MethodGet, req.remote, nil)
	if err != nil {
		return err
	}
	out.Header.Set("User-Agent", "dockyard")
	if req.brief {
		out.Header.Set("Accept", npmBrief)
	}
	if req.format == "pypi" && req.list {
		out.Header.Set("Accept", pypi.JSONType)
	}
	resp, err := c.client.Do(out)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		return errNotFound
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if req.format == "pypi" && req.list {
		if err := checkPypiPage(resp); err != nil {
			return err
		}
	}

	body, limit := io.Reader(resp.Body), int64(maxFileBytes)
	if req.list {
		limit = maxListBytes
	}
	if req.format == "npm" && req.list {
		c.lists <- struct{}{}
		defer func() { <-c.lists }()
		raw, err := io.ReadAll(io.LimitReader(body, limit+1))
		if err != nil {
			return err
		}
		if int64(len(raw)) > limit {
			return errors.New("list too large")
		}
		// Tarballs must come through here too, or the cache would be of no
		// use the day npmjs is down.
		body = bytes.NewReader(bytes.ReplaceAll(raw,
			[]byte(`"tarball":"`+c.cfg.Npm+"/"), []byte(`"tarball":"`+c.cfg.PublicURL+Prefix+"npm/")))
		limit = maxFileBytes // rewritten addresses may be longer
	}

	tmp, err := os.CreateTemp(filepath.Join(c.cfg.Dir, "tmp"), "get-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(body, limit+1))
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if n > limit {
		return errors.New("file too large")
	}
	if req.sha256 != "" && req.sha256 != hex.EncodeToString(sum.Sum(nil)) {
		return errors.New("checksum mismatch")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	if c.added.Add(n) > c.cfg.MaxBytes/10 && c.trimming.CompareAndSwap(false, true) {
		go func() {
			defer c.trimming.Store(false)
			if _, err := c.Trim(); err != nil {
				slog.Warn("library cache: cleanup failed", "err", err)
			}
		}()
	}
	return nil
}

// Trim removes the files unused for longest until the cache fits its limit.
func (c *Cache) Trim() (freed int64, err error) {
	c.added.Store(0)
	type entry struct {
		path string
		size int64
		used time.Time
	}
	var entries []entry
	var total int64
	err = filepath.WalkDir(c.cfg.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if filepath.Base(filepath.Dir(p)) == "tmp" {
			// Left by a crash; a download in progress is recent.
			if time.Since(info.ModTime()) > 2*fetchTimeout {
				_ = os.Remove(p)
			}
			return nil
		}
		entries = append(entries, entry{p, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, err
	}
	slices.SortFunc(entries, func(a, b entry) int { return a.used.Compare(b.used) })
	for _, e := range entries {
		if total <= c.cfg.MaxBytes {
			break
		}
		if err := os.Remove(e.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return freed, err
		}
		total -= e.size
		freed += e.size
	}
	return freed, nil
}
