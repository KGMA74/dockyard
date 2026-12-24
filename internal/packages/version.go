package packages

import (
	"strings"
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

func isPrerelease(v string) bool { return strings.Contains(v, "-") }

// highestVersion prefers stable versions; "" when there is none.
func highestVersion(versions []string) string {
	best := ""
	for _, v := range versions {
		if best == "" || (isPrerelease(best) && !isPrerelease(v)) ||
			(isPrerelease(best) == isPrerelease(v) && compareVersions(v, best) > 0) {
			best = v
		}
	}
	return best
}
