package manage

import (
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/theoqueyroux/mazu/internal/style"
)

const (
	// The second screen of a terminal has no history, and closing it brings the first one back.
	openScreen  = "\x1b[?1049h\x1b[?25l" // Also hides the cursor.
	closeScreen = "\x1b[?25h\x1b[?1049l"
	clearScreen = "\x1b[H" + clearBelow
)

// screen shows one text at a time in the whole window, or nothing if out is no terminal.
type screen struct {
	out    io.Writer
	opened bool
}

func (s *screen) show(text string) {
	file, ok := s.out.(*os.File)
	if !ok {
		return
	}
	width, height, err := term.GetSize(int(file.Fd()))
	if err != nil || width <= 0 || height <= 0 {
		return // It is no terminal.
	}
	if !s.opened {
		s.opened = true
		fmt.Fprint(s.out, openScreen)
	}
	fmt.Fprint(s.out, clearScreen+lastRows(text, width, height))
}

func (s *screen) close() {
	if s.opened {
		fmt.Fprint(s.out, closeScreen)
	}
}

// lastRows returns the lines at the end of text that fit in the window, where long ones wrap.
func lastRows(text string, width, height int) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	first := len(lines)
	for first > 0 {
		height -= max(1, (style.Width(lines[first-1])+width-1)/width)
		if height < 0 {
			break
		}
		first--
	}
	return strings.Join(lines[first:], "\n")
}
