package manage

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"golang.org/x/term"

	"github.com/theoqueyroux/mazu/internal/style"
	"github.com/theoqueyroux/mazu/internal/terminal"
)

const (
	// The second screen of a terminal has no history, and closing it brings the first one back.
	openScreen  = "\x1b[?1049h\x1b[?25l" // Also hides the cursor.
	closeScreen = "\x1b[?25h\x1b[?1049l"
	clearScreen = "\x1b[H" + clearBelow
)

// screen shows one text at a time in the whole window, or nothing if out is no terminal. Ctrl-Z
// brings the first screen back until mazu goes on.
type screen struct {
	out io.Writer

	sync.Mutex
	text   string
	opened bool
	paused bool
}

func newScreen(out io.Writer) *screen {
	s := &screen{out: out}
	terminal.OnPause(func() { s.pause(true) }, func() { s.pause(false) })
	return s
}

func (s *screen) show(text string) {
	s.Lock()
	defer s.Unlock()
	s.text = text
	s.draw()
}

func (s *screen) pause(paused bool) {
	s.Lock()
	defer s.Unlock()
	s.paused = paused
	if paused {
		s.leave()
	} else {
		s.draw()
	}
}

func (s *screen) close() {
	s.Lock()
	defer s.Unlock()
	s.text = ""
	s.leave()
}

func (s *screen) draw() {
	file, ok := s.out.(*os.File)
	if !ok || s.paused || s.text == "" {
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
	fmt.Fprint(s.out, clearScreen+lastRows(s.text, width, height))
}

func (s *screen) leave() {
	if s.opened {
		s.opened = false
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
