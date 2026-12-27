package manage

import (
	"io"
	"testing"
)

// The marked line is what Enter downloads.
func TestTypingMarksTheRightLine(t *testing.T) {
	few := []string{"1080p  x264  no Blu-ray  C411", "720p  x265  no Blu-ray  1337x", "show all 3"}
	all := []string{few[0], few[1], "1080p  x265  Blu-ray  C411  refused: remux"}
	for typed, want := range map[string]int{
		"": 0, "2": 1, "1080": 3, "720p": 4, "x265": 4, "c411 x265": 5, "bluray remux": 5, "9999": -1,
		"x265 bluray": 5, "x265 no blu-ray": 4,
	} {
		l := newPicker(io.Discard, "torrent:", few, all)
		for _, letter := range typed {
			l.press(string(letter))
		}
		got := -1
		if len(l.found) > 0 {
			got = l.found[l.at]
		}
		if got != want {
			t.Errorf("%q marks line %d, not %d", typed, got, want)
		}
	}
}
