package reference

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
)

var (
	ErrCrateName    = errors.New("this crate name cannot be stored: use lowercase letters, digits, '-' and '_', starting with a letter, at most 64 characters")
	ErrCrateVersion = errors.New("invalid version: use semantic versioning such as 1.2.0 or 1.2.0-rc.1 (build metadata with '+' is not supported)")

	reCrate        = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	reCrateVersion = regexp.MustCompile(`^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
)

// CargoRepo maps a crate to its repository.
func CargoRepo(name string) (string, error) {
	repo := "pkg/cargo/" + name
	if !reCrate.MatchString(name) {
		return repo, ErrCrateName
	}
	return repo, checkPackageRepo(repo)
}

// CheckCrateVersion reports whether version can be published.
func CheckCrateVersion(version string) error {
	if !reCrateVersion.MatchString(version) || !ValidTag(version) {
		return ErrCrateVersion
	}
	return nil
}

// cargoIndexPath is where cargo looks a crate up in an index.
func cargoIndexPath(name string) string {
	switch len(name) {
	case 1, 2:
		return string('0'+rune(len(name))) + "/" + name
	case 3:
		return "3/" + name[:1] + "/" + name
	}
	return name[:2] + "/" + name[2:4] + "/" + name
}

func parseCargo(method, rest string) (PackagePath, error) {
	p := PackagePath{Format: FormatCargo}
	if index, ok := strings.CutPrefix(rest, "index/"); ok {
		if index == "config.json" {
			p.Route = CargoConfig
			return p, nil
		}
		name := index[strings.LastIndex(index, "/")+1:]
		if err := p.setCargo(name); err != nil {
			return p, err
		}
		if index != cargoIndexPath(name) {
			return p, ErrPackagePath
		}
		p.Route = CargoIndex
		return p, nil
	}
	if rest == "api/v1/crates" {
		p.Route = CargoSearch
		return p, nil
	}
	crate, ok := strings.CutPrefix(rest, "api/v1/crates/")
	if !ok {
		return p, ErrPackagePath
	}
	if crate == "new" && method == http.MethodPut {
		p.Route = CargoPublish
		return p, nil
	}
	parts := strings.Split(crate, "/")
	if len(parts) != 3 {
		return p, ErrPackagePath
	}
	if err := p.setCargo(parts[0]); err != nil {
		return p, err
	}
	if err := CheckCrateVersion(parts[1]); err != nil {
		return p, err
	}
	p.Version, p.Filename = parts[1], CrateFilename(parts[0], parts[1])
	switch parts[2] {
	case "download":
		p.Route = CargoDownload
	case "yank":
		p.Route = CargoYank
	case "unyank":
		p.Route = CargoUnyank
	default:
		return p, ErrPackagePath
	}
	return p, nil
}

// CrateFilename is the name a crate's archive is stored under.
func CrateFilename(name, version string) string { return name + "-" + version + ".crate" }

func (p *PackagePath) setCargo(name string) (err error) {
	p.Name = name
	p.Repo, err = CargoRepo(name)
	return err
}
