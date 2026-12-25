package packages

import (
	"slices"
	"testing"
)

func TestPypiVersionOrder(t *testing.T) {
	want := []string{"0.9", "1.0.dev1", "1.0a1.dev1", "1.0a1", "1.0a2", "1.0b1", "1.0rc1", "1.0rc10", "1.0", "1.0.post1.dev1", "1.0.post1", "1.0.1", "1.10", "2024.1"}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, comparePypi)
	if !slices.Equal(got, want) {
		t.Errorf("order = %v\nwant    %v", got, want)
	}
	if comparePypi("1.0", "1.0.0") != 0 {
		t.Error("1.0 and 1.0.0 differ")
	}
	if got := highestVersion("pypi", []string{"1.0", "1.1rc1", "1.0.post1", "0.9"}); got != "1.0.post1" {
		t.Errorf("highest = %s", got)
	}
	if got := highestVersion("pypi", []string{"1.1rc1", "1.1a1"}); got != "1.1rc1" {
		t.Errorf("highest pre-release = %s", got)
	}
}
