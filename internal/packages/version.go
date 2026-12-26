package packages

import (
	"regexp"
	"strings"

	"dockyard/internal/reference"
)

// compareVersions orders versions for display, for Maven's <release> and for
// npm's fallback "latest". Numbers compare as numbers, and a version with a
// textual suffix (1.0.0-rc.1) comes before the one without. That is semver's
// order and close enough to Maven's: build tools resolve ranges themselves
// from the full list.
func compareVersions(a, b string) int {
	ra, pa, _ := strings.Cut(a, "-")
	rb, pb, _ := strings.Cut(b, "-")
	if c := compareParts(ra, rb); c != 0 {
		return c
	}
	switch {
	case pa == pb:
		return 0
	case pa == "":
		return 1
	case pb == "":
		return -1
	}
	return compareParts(pa, pb)
}

func compareParts(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		if i >= len(as) {
			return -1
		}
		if i >= len(bs) {
			return 1
		}
		if c := comparePart(as[i], bs[i]); c != 0 {
			return c
		}
	}
	return 0
}

func comparePart(a, b string) int {
	na, nb := isNumber(a), isNumber(b)
	switch {
	case na && nb:
		// By length then text: no overflow on date-like versions.
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	case na:
		return -1
	case nb:
		return 1
	}
	return strings.Compare(a, b)
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func isPrerelease(format string, v string) bool {
	if format == string(reference.FormatPypi) {
		return pypiOrder(v).prerelease
	}
	return strings.Contains(v, "-")
}

// versionOrder is how a format's versions compare.
func versionOrder(format string) func(a, b string) int {
	switch format {
	case string(reference.FormatPypi):
		return comparePypi
	case string(reference.FormatGo):
		return func(a, b string) int {
			return compareVersions(strings.TrimPrefix(a, "v"), strings.TrimPrefix(b, "v"))
		}
	}
	return compareVersions
}

var rePypiParts = regexp.MustCompile(`^([0-9.]+?)(?:(a|b|rc)(\d+))?(?:\.post(\d+))?(?:\.dev(\d+))?$`)

type pypiKey struct {
	release    string
	rest       string // compares after the release
	prerelease bool
}

// pypiOrder reads a normalized PEP 440 version, whose order is:
// 1.0.dev1, 1.0a1.dev1, 1.0a1, 1.0b1, 1.0rc1, 1.0, 1.0.post1.dev1, 1.0.post1.
func pypiOrder(v string) pypiKey {
	m := rePypiParts.FindStringSubmatch(v)
	if m == nil {
		return pypiKey{release: v}
	}
	phase, number := "4", "0" // a release
	switch {
	case m[2] != "":
		phase, number = map[string]string{"a": "1", "b": "2", "rc": "3"}[m[2]], m[3]
	case m[5] != "" && m[4] == "":
		phase = "0" // only a .dev
	}
	post, dev := "0", "1.0"
	if m[4] != "" {
		post = "1." + m[4]
	} else {
		post += ".0"
	}
	if m[5] != "" {
		dev = "0." + m[5]
	}
	release := m[1]
	for strings.HasSuffix(release, ".0") { // 1.0 and 1.0.0 are equal
		release = strings.TrimSuffix(release, ".0")
	}
	return pypiKey{release, phase + "." + number + "." + post + "." + dev, m[2] != "" || m[5] != ""}
}

func comparePypi(a, b string) int {
	ka, kb := pypiOrder(a), pypiOrder(b)
	if c := compareParts(ka.release, kb.release); c != 0 {
		return c
	}
	return compareParts(ka.rest, kb.rest)
}

// highestVersion prefers stable versions; "" when there is none.
func highestVersion(format string, versions []string) string {
	compare := versionOrder(format)
	best := ""
	for _, v := range versions {
		if best == "" || (isPrerelease(format, best) && !isPrerelease(format, v)) ||
			(isPrerelease(format, best) == isPrerelease(format, v) && compare(v, best) > 0) {
			best = v
		}
	}
	return best
}
