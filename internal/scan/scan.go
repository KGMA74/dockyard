package scan

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"dockyard/internal/events"
	"dockyard/internal/reference"
	"dockyard/internal/store"
)

// Config holds the operator-provided settings the dispatcher needs.
type Config struct {
	TrivyBin       string // path to the trivy binary, e.g. "/trivy"
	TrivyServerURL string // TRIVY_SERVER_URL — optional; empty = standalone mode (trivy manages its own DB)
	TrivyCacheDir  string // persistent dir for trivy's vulnerability DB / image cache
	RegistryURL    string // how trivy reaches Dockyard's own /v2 endpoint
	// RegistryToken, when set, mints the credential trivy pulls with: a
	// token for repo alone, pull only, valid for ttl. Nil when the registry
	// trivy pulls from needs none from Dockyard (V2 auth off, proxy mode).
	RegistryToken func(repo string, ttl time.Duration) (string, error)
	// LibraryManifest reads what a library declares; nil when libraries are off.
	LibraryManifest LibraryManifest

	Insecure       bool          // pass --insecure to trivy (plain HTTP / self-signed local pulls)
	Offline        bool          // TRIVY_OFFLINE — never download the DBs, scan with the seeded/cached ones
	Timeout        time.Duration // per-scan subprocess timeout
	MaxReportBytes int64
	DedupWindow    time.Duration // reuse a recent successful scan instead of re-running
}

const (
	// scanTokenGrace is how much longer than the scan timeout the scanner's
	// registry token lives.
	scanTokenGrace = time.Minute

	// dbRefreshInterval is how often the dispatcher refreshes trivy's
	// databases, scans never doing it themselves. Trivy publishes its
	// vulnerability DB every 6 hours and treats one as current for a day.
	dbRefreshInterval = 12 * time.Hour

	// dbRefreshTimeout bounds one refresh: the Java DB is ~1 GB compressed.
	dbRefreshTimeout = 30 * time.Minute
)

// Dispatcher runs at most one trivy scan at a time (image pulls + extraction
// are CPU/disk heavy; unbounded parallelism is a real risk on a small host).
type Dispatcher struct {
	store *store.Store
	cfg   Config
	hub   *events.Hub

	wake     chan struct{}
	interval time.Duration
	mu       sync.Mutex // serializes runNext invocations
}

func NewDispatcher(st *store.Store, cfg Config) *Dispatcher {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Minute
	}
	if cfg.MaxReportBytes <= 0 {
		cfg.MaxReportBytes = 20 << 20
	}
	if cfg.DedupWindow <= 0 {
		cfg.DedupWindow = time.Hour
	}
	// Trivy resolves its temporary files against another directory than ours:
	// with a relative one, such as the default ./data/registry gives, its
	// databases never got refreshed.
	if cfg.TrivyCacheDir != "" {
		if abs, err := filepath.Abs(cfg.TrivyCacheDir); err == nil {
			cfg.TrivyCacheDir = abs
		}
	}
	d := &Dispatcher{
		store:    st,
		cfg:      cfg,
		wake:     make(chan struct{}, 1),
		interval: 15 * time.Second,
	}
	// No trivy process runs yet: clear what a previous run left in the
	// scratch dir, including the registry auth of an interrupted scan.
	if err := resetScratchDir(cfg.TrivyCacheDir); err != nil {
		slog.Warn("scan: could not reset trivy's scratch dir", "dir", scratchDir(cfg.TrivyCacheDir), "err", err)
	}

	closeInterrupted(st)

	if cfg.Offline || cfg.TrivyBin == "" {
		if cfg.TrivyCacheDir != "" && !fileExists(filepath.Join(cfg.TrivyCacheDir, "java-db", "metadata.json")) {
			slog.Warn("scan: no Java DB in the trivy cache and TRIVY_OFFLINE=true: images with Java dependencies cannot be scanned until one is provided (image built with --build-arg TRIVY_JAVA_DB=true)", "cache", cfg.TrivyCacheDir)
		}
	} else {
		// Scans run with --skip-db-update/--skip-java-db-update, so the
		// databases must be there first: the first refresh holds the scan
		// lock, and scans queued meanwhile wait for it.
		d.mu.Lock()
		go func() {
			defer d.mu.Unlock()
			d.refreshDBs()
		}()
		go d.refreshLoop()
	}
	go d.loop()
	return d
}

// refreshDBs downloads or updates trivy's databases, best effort: on failure
// scans go on with what the cache already has. The vulnerability DB is only
// needed in standalone mode — a trivy server keeps its own — while the Java
// DB is used client-side in both modes. Callers hold d.mu, so a refresh never
// runs under a scan.
func (d *Dispatcher) refreshDBs() {
	dbs := []string{javaDB}
	if d.cfg.TrivyServerURL == "" {
		dbs = []string{vulnDB, javaDB}
	}
	for _, which := range dbs {
		ctx, cancel := context.WithTimeout(context.Background(), dbRefreshTimeout)
		start := time.Now()
		err := downloadTrivyDB(ctx, d.cfg.TrivyBin, d.cfg.TrivyCacheDir, which)
		cancel()
		name := map[string]string{vulnDB: "vulnerability DB", javaDB: "Java DB"}[which]
		if err != nil {
			slog.Warn("scan: "+name+" refresh failed, scans use the cached one if any", "err", err)
			continue
		}
		slog.Info("scan: "+name+" is up to date", "took", time.Since(start).Round(time.Second))
	}
}

func (d *Dispatcher) refreshLoop() {
	ticker := time.NewTicker(dbRefreshInterval)
	defer ticker.Stop()
	for range ticker.C {
		d.mu.Lock()
		d.refreshDBs()
		d.mu.Unlock()
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// SetHub wires the dispatcher to the in-process event hub so scan completion
// shows up in the SSE feed and fans out to subscribed webhooks.
func (d *Dispatcher) SetHub(hub *events.Hub) { d.hub = hub }

// EnqueueResult reports whether a fresh scan was queued or an existing
// successful one was reused (dedup).
type EnqueueResult struct {
	Scan   *store.ScanResult
	Cached bool
}

// Enqueue queues a scan for name/reference (already resolved to digest by
// the caller). If a successful scan for this digest completed within the
// configured dedup window, that result is returned instead of re-queuing.
func (d *Dispatcher) Enqueue(name, reference, digest, requestedBy string) (*EnqueueResult, error) {
	if latest, err := d.store.LatestScanForDigest(digest); err == nil {
		if finishedAt, ok := parseTime(latest.FinishedAt); ok && time.Since(finishedAt) < d.cfg.DedupWindow {
			return &EnqueueResult{Scan: latest, Cached: true}, nil
		}
	} else if !errors.Is(err, store.ErrScanNotFound) {
		return nil, err
	}

	sc, err := d.store.EnqueueScan(name, reference, digest, requestedBy)
	if err != nil {
		return nil, err
	}
	select {
	case d.wake <- struct{}{}:
	default:
	}
	return &EnqueueResult{Scan: sc}, nil
}

func parseTime(s *string) (time.Time, bool) {
	if s == nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		// created_at/finished_at use the sqlite strftime format with fractional
		// seconds; RFC3339 parses it too since it's a valid subset, but fall
		// back explicitly in case of drift.
		t, err = time.Parse("2006-01-02T15:04:05.999999999Z", *s)
		if err != nil {
			return time.Time{}, false
		}
	}
	return t, true
}

func (d *Dispatcher) loop() {
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		select {
		case <-d.wake:
		case <-ticker.C:
		}
		d.runNext()
	}
}

// runNext picks up the oldest queued scan, if any, and runs it to
// completion. The mutex ensures only one trivy subprocess runs at a time.
func (d *Dispatcher) runNext() {
	d.mu.Lock()
	defer d.mu.Unlock()

	sc, err := d.store.NextQueuedScan()
	if err != nil {
		slog.Error("scan: queue query failed", "err", err)
		return
	}
	if sc == nil {
		return
	}
	if err := d.store.MarkScanRunning(sc.ID); err != nil {
		slog.Error("scan: mark running failed", "id", sc.ID, "err", err)
		return
	}

	if err := d.execute(sc); err != nil {
		if merr := d.store.MarkScanFailed(sc.ID, err.Error()); merr != nil {
			slog.Error("scan: mark failed failed", "id", sc.ID, "err", merr)
		}
		slog.Warn("scan: failed", "id", sc.ID, "name", sc.Name, "digest", sc.Digest, "err", err)
		d.publish(sc.Name, sc.Reference, sc.RequestedBy)
		return
	}
	d.publish(sc.Name, sc.Reference, sc.RequestedBy)
}

func (d *Dispatcher) execute(sc *store.ScanResult) error {
	ctx, cancel := context.WithTimeout(context.Background(), d.cfg.Timeout)
	defer cancel()

	var report []byte
	var note string
	var err error
	if reference.IsPackageRepo(sc.Name) {
		report, note, err = d.scanLibrary(ctx, sc.Name, sc.Reference)
	} else {
		report, err = d.scanImage(ctx, sc)
	}
	if err != nil {
		return err
	}
	counts, err := tallySeverities(report)
	if err != nil {
		return err
	}
	// Recorded before the scan is marked succeeded: the pull gate never sees
	// a finished scan without its vulnerability list.
	vulns, err := distinctVulnerabilities(report)
	if err != nil {
		return err
	}
	if err := d.store.RecordScanVulnerabilities(sc.ID, vulns); err != nil {
		return fmt.Errorf("scan: record vulnerabilities: %w", err)
	}
	version, err := trivyVersion(ctx, d.cfg.TrivyBin, d.cfg.TrivyCacheDir)
	if err != nil {
		version = ""
	}
	reportGz, err := gzipCompress(report)
	if err != nil {
		return fmt.Errorf("scan: compress report: %w", err)
	}
	if note != "" {
		if err := d.store.SetScanNote(sc.ID, note); err != nil {
			return err
		}
	}
	return d.store.MarkScanSucceeded(sc.ID, counts.Critical, counts.High, counts.Medium, counts.Low, counts.Unknown, reportGz, version)
}

// scanImage runs trivy on the scan's image and returns its report. With a
// token source, the token exists on disk only while trivy runs: its
// DOCKER_CONFIG directory is removed as soon as trivy exits, whatever the
// outcome, before the scan is recorded.
func (d *Dispatcher) scanImage(ctx context.Context, sc *store.ScanResult) ([]byte, error) {
	run := trivyRun{
		bin:      d.cfg.TrivyBin,
		server:   d.cfg.TrivyServerURL,
		cacheDir: d.cfg.TrivyCacheDir,
		imageRef: fmt.Sprintf("%s/%s@%s", d.cfg.RegistryURL, sc.Name, sc.Digest),
		insecure: d.cfg.Insecure,
		timeout:  d.cfg.Timeout,
		maxBytes: d.cfg.MaxReportBytes,
	}
	if d.cfg.RegistryToken != nil {
		// Trivy does not refresh it, so it must outlive the scan, whose
		// subprocess is killed at Timeout.
		token, err := d.cfg.RegistryToken(sc.Name, d.cfg.Timeout+scanTokenGrace)
		if err != nil {
			return nil, fmt.Errorf("scan: issue the scanner's registry token: %w", err)
		}
		// Keyed by Dockyard's host:port alone, so trivy presents the token
		// there and nowhere else (not to ghcr.io for a DB, for instance).
		dir, err := writeRegistryAuth(scratchDir(d.cfg.TrivyCacheDir), d.cfg.RegistryURL, token)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := os.RemoveAll(dir); err != nil {
				slog.Warn("scan: could not remove the scan's registry auth", "dir", dir, "err", err)
			}
		}()
		run.dockerConfig, run.secret = dir, token
	}
	return runTrivy(ctx, run)
}

func (d *Dispatcher) publish(name, reference, actor string) {
	if d.hub == nil {
		return
	}
	d.hub.Publish(events.Event{Type: "scan", Name: name, Tag: reference, Actor: actor})
}

func gzipCompress(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
