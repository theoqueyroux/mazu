package releases

import "testing"

// A wrong order would downgrade a mazu that is newer than the last release.
func TestNewer(t *testing.T) {
	const early, late = "v0.1.3-0.20261225210000-ffffffffffff", "v0.1.3-0.20261226080000-000000000000"
	ascending := []string{"v0.1.2", early, late, "v0.1.3", "v0.1.10", "v0.2.0", "v1.0.0"}
	for i, older := range ascending {
		for j, newer := range ascending {
			if got := Newer(newer, older); got != (j > i) {
				t.Errorf("Newer(%s, %s) = %v", newer, older, got)
			}
		}
	}
	for _, unknown := range []string{"", "(devel)", "v0.0.0-20261225210000-5c9bc85abcde"} {
		if Newer("v0.1.3", unknown) || Newer(unknown, "v0.1.3") {
			t.Errorf("compared the unknown version %q", unknown)
		}
	}
	if Newer("v0.1.2", "v0.1.2+dirty") {
		t.Error("a release replaces the same one with changes")
	}
}
