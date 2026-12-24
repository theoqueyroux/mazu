package image

import "testing"

func TestNewestIgnoresPreviewsDatesAndOtherMajors(t *testing.T) {
	tags := []string{
		"latest", "2026122112", "12", "12.3", "12.10", "12.10.0", "12.9", "12.11-rc1", "13.0", "11.5",
		"20240303.2-unstable",
	}
	within, beyond := newest(tags, 12)
	// Registries move 12.10 to every new patch.
	if within.String() != "12.10.0" || beyond.String() != "13.0" {
		t.Errorf("got %s and %s, want 12.10.0 and 13.0", within, beyond)
	}
}
