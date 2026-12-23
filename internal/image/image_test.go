package image

import "testing"

func TestNewestIgnoresPreviewsDatesAndOtherMajors(t *testing.T) {
	tags := []string{
		"latest", "2026122112", "12", "12.3", "12.10", "12.9", "12.11-rc1", "13.0", "11.5",
		"20240303.2-unstable",
	}
	within, beyond := newest(tags, 12)
	if within.String() != "12.10" || beyond.String() != "13.0" {
		t.Errorf("got %s and %s, want 12.10 and 13.0", within, beyond)
	}
}

func TestNewestPrefersTheTagThatDoesNotMove(t *testing.T) {
	within, _ := newest([]string{"5.0.0.3190", "5.0", "5.0.0", "5.0.0.3041"}, 5)
	if within.String() != "5.0.0.3190" {
		t.Errorf("got %s, want 5.0.0.3190", within)
	}
}
