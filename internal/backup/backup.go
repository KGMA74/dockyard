// Package backup copies Dockyard's database (accounts, robots, policies,
// scans, audit log) to an S3 bucket every night. Images and libraries are not
// part of it: they are plain files or objects, copied by ordinary tools.
package backup

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"dockyard/internal/store"

	"github.com/labstack/echo/v4"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type Config struct {
	Endpoint, AccessKey, SecretKey, Bucket, Region string
	Secure                                         bool
	Prefix                                         string // "backups/"
	Keep                                           int    // newest ones kept
}

// Backup is one stored copy.
type Backup struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

const timeLayout = "20060102T150405Z"

// Only objects named like this are ever listed, restored or deleted: the
// prefix may hold other people's files.
var backupName = regexp.MustCompile(`^dockyard-(\d{8}T\d{6}Z)\.db\.gz$`)

var ErrNone = errors.New("no backup found")

type Service struct {
	cfg    Config
	client *minio.Client
	db     *store.Store
	tmpDir string

	running sync.Mutex
	mu      sync.Mutex
	lastErr string
}

func (c Config) connect() (*minio.Client, error) {
	switch {
	case c.Endpoint == "" || strings.Contains(c.Endpoint, "://"):
		return nil, errors.New("BACKUP_S3_ENDPOINT (or S3_ENDPOINT) must be host:port, without http://")
	case c.Bucket == "":
		return nil, errors.New("BACKUP_S3_BUCKET (or S3_BUCKET) is empty")
	case c.Keep < 1:
		return nil, errors.New("BACKUP_KEEP must be at least 1")
	}
	return minio.New(c.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""),
		Secure: c.Secure,
		Region: c.Region,
	})
}

// New prepares the service. tmpDir receives the copy before it is sent.
func New(cfg Config, db *store.Store, tmpDir string) (*Service, error) {
	client, err := cfg.connect()
	if err != nil {
		return nil, err
	}
	return &Service{cfg: cfg, client: client, db: db, tmpDir: tmpDir}, nil
}

// Run copies the database and drops the oldest backups.
func (s *Service) Run(ctx context.Context) (b Backup, err error) {
	s.running.Lock()
	defer s.running.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.lastErr = ""
		if err != nil {
			s.lastErr = err.Error()
		}
	}()

	dir, err := os.MkdirTemp(s.tmpDir, "backup-*")
	if err != nil {
		return b, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	plain := filepath.Join(dir, "dockyard.db")
	if err := s.db.CopyTo(ctx, plain); err != nil {
		return b, fmt.Errorf("copy the database: %w", err)
	}
	packed := plain + ".gz"
	if err := compress(plain, packed); err != nil {
		return b, err
	}
	b.CreatedAt = time.Now().UTC().Truncate(time.Second)
	b.Name = "dockyard-" + b.CreatedAt.Format(timeLayout) + ".db.gz"
	info, err := s.client.FPutObject(ctx, s.cfg.Bucket, s.cfg.Prefix+b.Name, packed, minio.PutObjectOptions{ContentType: "application/gzip"})
	if err != nil {
		return b, fmt.Errorf("send the backup: %w", err)
	}
	b.Size = info.Size
	if err := s.prune(ctx); err != nil {
		slog.Warn("backup: old backups not removed", "err", err)
	}
	return b, nil
}

func compress(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(out)
	_, err = io.Copy(zw, in)
	return errors.Join(err, zw.Close(), out.Close())
}

func (s *Service) prune(ctx context.Context) error {
	backups, err := list(ctx, s.client, s.cfg)
	if err != nil {
		return err
	}
	for _, b := range backups[min(s.cfg.Keep, len(backups)):] {
		if err := s.client.RemoveObject(ctx, s.cfg.Bucket, s.cfg.Prefix+b.Name, minio.RemoveObjectOptions{}); err != nil {
			return err
		}
	}
	return nil
}

// list returns the backups, newest first.
func list(ctx context.Context, client *minio.Client, cfg Config) ([]Backup, error) {
	out := []Backup{}
	for obj := range client.ListObjects(ctx, cfg.Bucket, minio.ListObjectsOptions{Prefix: cfg.Prefix}) {
		if obj.Err != nil {
			return nil, obj.Err
		}
		name := strings.TrimPrefix(obj.Key, cfg.Prefix)
		m := backupName.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		created, err := time.Parse(timeLayout, m[1])
		if err != nil {
			continue
		}
		out = append(out, Backup{Name: name, Size: obj.Size, CreatedAt: created})
	}
	slices.SortFunc(out, func(a, b Backup) int { return strings.Compare(b.Name, a.Name) })
	return out, nil
}

// Restore puts a backup in place of the database at path; name "latest"
// takes the newest. The server must be stopped. The database already there,
// if any, is kept next to it under another name.
func Restore(ctx context.Context, cfg Config, name, path string) (Backup, error) {
	client, err := cfg.connect()
	if err != nil {
		return Backup{}, err
	}
	backups, err := list(ctx, client, cfg)
	if err != nil {
		return Backup{}, err
	}
	at := slices.IndexFunc(backups, func(b Backup) bool { return name == "latest" || b.Name == name })
	if at < 0 {
		return Backup{}, ErrNone
	}
	chosen := backups[at]
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return chosen, err
	}
	incoming := path + ".restoring"
	_ = os.Remove(incoming)
	defer func() { _ = os.Remove(incoming) }()
	if err := download(ctx, client, cfg, chosen.Name, incoming); err != nil {
		return chosen, err
	}
	if err := store.Check(incoming); err != nil {
		return chosen, fmt.Errorf("%s is damaged: %w", chosen.Name, err)
	}
	// The write-ahead log belongs to the old database: left in place, SQLite
	// would replay it onto the restored one.
	aside := path + ".before-restore-" + time.Now().UTC().Format(timeLayout)
	for _, suffix := range []string{"-wal", "-shm", ""} {
		if err := os.Rename(path+suffix, aside+suffix); err != nil && !os.IsNotExist(err) {
			return chosen, err
		}
	}
	return chosen, os.Rename(incoming, path)
}

func download(ctx context.Context, client *minio.Client, cfg Config, name, to string) error {
	obj, err := client.GetObject(ctx, cfg.Bucket, cfg.Prefix+name, minio.GetObjectOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = obj.Close() }()
	zr, err := gzip.NewReader(obj)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, zr) //nolint:gosec // our own backup, from the operator's bucket
	return errors.Join(err, zr.Close(), out.Close())
}

// Handler — /api/admin/backups. s is nil when backups are off.
type Handler struct{ s *Service }

func NewHandler(s *Service) *Handler { return &Handler{s: s} }

// List — GET /api/admin/backups
func (h *Handler) List(c echo.Context) error {
	if h.s == nil {
		return c.JSON(http.StatusOK, map[string]any{"enabled": false, "backups": []Backup{}, "location": "", "keep": 0, "last_error": ""})
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 15*time.Second)
	defer cancel()
	h.s.mu.Lock()
	lastErr := h.s.lastErr
	h.s.mu.Unlock()
	backups, err := list(ctx, h.s.client, h.s.cfg)
	if err != nil {
		// The page must still say backups are on, and that they are broken.
		backups, lastErr = []Backup{}, err.Error()
	}
	return c.JSON(http.StatusOK, map[string]any{
		"enabled": true, "backups": backups, "keep": h.s.cfg.Keep, "last_error": lastErr,
		"location": h.s.cfg.Endpoint + "/" + h.s.cfg.Bucket + "/" + h.s.cfg.Prefix,
	})
}

// Run — POST /api/admin/backups
func (h *Handler) Run(c echo.Context) error {
	if h.s == nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "backups are off: set BACKUP_ENABLED=true"})
	}
	b, err := h.s.Run(c.Request().Context())
	if err != nil {
		return c.JSON(http.StatusBadGateway, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusCreated, b)
}
