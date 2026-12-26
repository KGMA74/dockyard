package reference

import (
	"errors"
	"regexp"
	"strings"
)

var (
	ErrComposerName    = errors.New("this package name cannot be stored: Composer names are <vendor>/<package>, in lowercase letters and digits separated by '.', '_' or '-'")
	ErrComposerVersion = errors.New("invalid version: use 1.2.0, or 1.2.0-alpha.1, 1.2.0-beta.1 and 1.2.0-rc.1 for a pre-release, without a leading 'v'")

	reComposerVersion = regexp.MustCompile(`^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-(?:alpha|beta|rc)\.(?:0|[1-9]\d*))?$`)
)

// ComposerRepo maps a PHP package to its repository.
func ComposerRepo(name string) (string, error) {
	repo := "pkg/composer/" + name
	if strings.Count(name, "/") != 1 || !ValidName(name) {
		return repo, ErrComposerName
	}
	return repo, checkPackageRepo(repo)
}

// CheckComposerVersion accepts one spelling per version: to Composer 1.0,
// v1.0.0 and 1.0.0 are the same one, and could hold different content.
func CheckComposerVersion(version string) error {
	if !reComposerVersion.MatchString(version) || !ValidTag(version) {
		return ErrComposerVersion
	}
	return nil
}

func parseComposer(rest string) (PackagePath, error) {
	p := PackagePath{Format: FormatComposer}
	if rest == "packages.json" {
		p.Route = ComposerRoot
		return p, nil
	}
	if name, ok := strings.CutPrefix(rest, "p2/"); ok {
		p.Route = ComposerPackage
		if name, ok = strings.CutSuffix(name, ".json"); !ok {
			return p, ErrPackagePath
		}
		name, p.Dev = strings.CutSuffix(name, "~dev")
		return p, p.setComposer(name)
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 4 || parts[0] != "files" {
		return p, ErrPackagePath
	}
	version, ok := strings.CutSuffix(parts[3], ".zip")
	if !ok {
		return p, ErrPackagePath
	}
	if err := p.setComposer(parts[1] + "/" + parts[2]); err != nil {
		return p, err
	}
	p.Route, p.Version, p.Filename = ComposerFile, version, parts[2]+"-"+version+".zip"
	return p, CheckComposerVersion(version)
}

func (p *PackagePath) setComposer(name string) (err error) {
	p.Name = name
	p.Repo, err = ComposerRepo(name)
	return err
}
