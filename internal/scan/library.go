package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"dockyard/internal/events"
	"dockyard/internal/reference"
)

// Scanning a library means scanning what it brings along: the dependencies
// it declares. There is no image to pull: trivy reads a manifest file written
// to a scratch directory.
//
//   - Maven: the published POM. Trivy also follows the dependencies of the
//     dependencies, on Maven Central, unless TRIVY_OFFLINE is set.
//   - npm: a published package.json holds ranges ("^4.17.0"), and what gets
//     installed depends on the day. The lowest version each range accepts is
//     checked: if it is vulnerable, the package lets its users keep it.
//   - PyPI, Cargo and Composer: the same, from the requirements sent when
//     publishing.
//   - Go: go.mod names exact versions, those of the indirect ones included.

// LibraryManifest returns a library version's dependency document: the POM
// for Maven, package.json for npm, else what packages.DependencyDocument says.
type LibraryManifest func(repo, version string) ([]byte, error)

// libraryScanDelay leaves time for all the files of a version to arrive:
// Gradle and Maven send them one by one.
const libraryScanDelay = 30 * time.Second

// directOnly is the note of a Maven scan that could not follow the
// dependencies of the dependencies.
const directOnly = "direct dependencies only: Maven Central did not answer or limited the requests"

// scanLibrary returns trivy's report, and what it does not cover, if anything.
func (d *Dispatcher) scanLibrary(ctx context.Context, repo, version string) (report []byte, note string, err error) {
	if d.cfg.LibraryManifest == nil {
		return nil, "", errors.New("scan: libraries are not enabled")
	}
	doc, err := d.cfg.LibraryManifest(repo, version)
	if err != nil {
		return nil, "", fmt.Errorf("scan: read the library's dependencies: %w", err)
	}
	file, offline := "pom.xml", d.cfg.Offline
	format, _, _ := reference.PackageFromRepo(repo)
	var lock func([]byte) ([]byte, error)
	switch format {
	case reference.FormatNpm:
		file, lock = "package-lock.json", npmLock
	case reference.FormatPypi:
		file, lock = "requirements.txt", pypiLock
	case reference.FormatCargo:
		file, lock = "Cargo.lock", cargoLock
	case reference.FormatComposer:
		file, lock = "composer.lock", composerLock
	case reference.FormatGo:
		file, lock = "go.mod", goModFile
	}
	if lock != nil {
		offline = true // nothing to look up
		if doc, err = lock(doc); err != nil {
			return nil, "", err
		}
	}
	scratch := scratchDir(d.cfg.TrivyCacheDir)
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return nil, "", err
	}
	dir, err := os.MkdirTemp(scratch, "library-*")
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.WriteFile(filepath.Join(dir, file), doc, 0o600); err != nil {
		return nil, "", err
	}
	run := func(offline bool, timeout time.Duration) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		args := buildLibraryArgs(d.cfg.TrivyServerURL, d.cfg.TrivyCacheDir, dir, offline, timeout)
		cmd := exec.CommandContext(ctx, d.cfg.TrivyBin, args...) //nolint:gosec // operator-controlled binary and settings, our own directory
		cmd.Env = trivyEnv(d.cfg.TrivyCacheDir)
		return runTrivyWithCmd(cmd, d.cfg.MaxReportBytes, "")
	}
	if offline {
		report, err = run(true, d.cfg.Timeout)
		return report, "", err
	}
	// Half the time: enough must be left for the fallback.
	report, err = run(false, d.cfg.Timeout/2)
	if err == nil {
		return report, "", nil
	}
	slog.Warn("scan: could not resolve transitive dependencies, checking the direct ones", "repo", repo, "version", version, "err", err)
	report, err = run(true, d.cfg.Timeout/2)
	return report, directOnly, err
}

func buildLibraryArgs(server, cacheDir, dir string, offline bool, timeout time.Duration) []string {
	args := []string{"fs", "--cache-dir", cacheDir, "--format", "json", "--scanners", "vuln", "--list-all-pkgs=false", "--quiet"}
	if timeout > 0 {
		args = append(args, "--timeout", timeout.String())
	}
	args = append(args, "--skip-java-db-update")
	if server == "" {
		args = append(args, "--skip-db-update")
	} else {
		args = append(args, "--server", server)
	}
	if offline {
		args = append(args, "--offline-scan")
	}
	return append(args, dir)
}

var npmVersion = regexp.MustCompile(`^(\d+)(?:\.(\d+|[xX*]))?(?:\.(\d+|[xX*]))?(-[0-9A-Za-z.-]+)?`)

// lowestVersion returns the lowest version an npm range accepts, "" when it
// names none ("*", "latest", "<2", a git address).
func lowestVersion(spec string) string {
	spec, _, _ = strings.Cut(spec, "||")
	spec = strings.TrimSpace(spec)
	if rest, ok := strings.CutPrefix(spec, "npm:"); ok { // alias: npm:name@range
		spec = rest[strings.LastIndex(rest, "@")+1:]
	}
	if strings.HasPrefix(spec, "<") {
		return ""
	}
	m := npmVersion.FindStringSubmatch(strings.TrimLeft(spec, "^~>=v "))
	if m == nil {
		return ""
	}
	number := func(s string) string {
		if s == "" || strings.ContainsAny(s, "xX*") {
			return "0"
		}
		return s
	}
	return m[1] + "." + number(m[2]) + "." + number(m[3]) + m[4]
}

// npmLock turns a published package.json into the lockfile trivy reads.
func npmLock(packageJSON []byte) ([]byte, error) {
	var meta struct {
		Name                 string            `json:"name"`
		Version              string            `json:"version"`
		Dependencies         map[string]string `json:"dependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
		PeerDependencies     map[string]string `json:"peerDependencies"`
	}
	if err := json.Unmarshal(packageJSON, &meta); err != nil {
		return nil, fmt.Errorf("scan: package.json: %w", err)
	}
	declared := map[string]string{}
	packages := map[string]any{}
	// Peers first: npm copies optional dependencies into dependencies, and a
	// name in two lists keeps the version it is installed with.
	for _, list := range []map[string]string{meta.PeerDependencies, meta.OptionalDependencies, meta.Dependencies} {
		for name, spec := range list {
			if version := lowestVersion(spec); version != "" {
				declared[name] = version
				packages["node_modules/"+name] = map[string]string{"version": version}
			}
		}
	}
	packages[""] = map[string]any{"name": meta.Name, "version": meta.Version, "dependencies": declared}
	return json.Marshal(map[string]any{"name": meta.Name, "version": meta.Version, "lockfileVersion": 3, "packages": packages})
}

// whenComplete delays the scan of a library until its files have arrived.
func whenComplete(e events.Event, then func(events.Event)) {
	e.Name = e.Repo
	time.AfterFunc(libraryScanDelay, func() { then(e) })
}
