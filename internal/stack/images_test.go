package stack

import "testing"

const digest = "@sha256:fcdbc4ac4a66d8c205ac67e4fe1b578158aaee0a50369c3d04918977f4f359c4"

func parse(t *testing.T, service, reference string) Images {
	t.Helper()
	images, err := ParseImages([]byte(
		`{"services": {"` + service + `": {"image": "` + reference + digest + `"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	return images
}

func TestAtLeastNeverLowersAVersion(t *testing.T) {
	minimum := parse(t, "sonarr", "example.org/sonarr:5.0.0.900")
	for installed, want := range map[string]string{
		"5.0.0.1000": "5.0.0.1000",
		"5.0.0.899":  "5.0.0.900",
	} {
		images := parse(t, "sonarr", "example.org/sonarr:"+installed).AtLeast(minimum)
		if got := images["sonarr"].Version.String(); got != want {
			t.Errorf("%s became %s, want %s", installed, got, want)
		}
	}
}
