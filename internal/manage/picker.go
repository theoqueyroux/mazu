package manage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/term"

	"github.com/theoqueyroux/mazu/internal/mcp"
	"github.com/theoqueyroux/mazu/internal/style"
	"github.com/theoqueyroux/mazu/internal/terminal"
)

// What readKey returns for the keys that are no text.
const (
	keyEscape   = "\x1b"
	keyUp       = "\x1b[A"
	keyDown     = "\x1b[B"
	keyPageUp   = "\x1b[5~"
	keyPageDown = "\x1b[6~"
	keyClear    = "\x15" // Ctrl-U
	keyEnd      = "\x04" // Ctrl-D

	pickerPage = 10
	// A window that loses height, as when the keyboard of a phone opens, moves its first rows out of
	// reach. So the list takes no more rows than most windows keep, or its top would stay behind.
	pickerHeight = 16
	pickerKeys   = "up/down move   enter choose   type to filter   esc back"
	// In a line that is too long for the window, the terminal cuts wide letters instead of wrapping
	// them, so that every row stays one row.
	wrapOff, wrapOn = "\x1b[?7l", "\x1b[?7h"
)

// pick is choose with a list to move in, which leaves nothing on the screen. What is typed is the
// number of an option if there is one, and otherwise words that a line must have. Esc returns
// mcp.ErrBack. Without a terminal it is choose.
func (p prompt) pick(
	ctx context.Context, question string, options []string, more ...mcp.More,
) (picked int, err error) {
	if !terminal.Hushed() || os.Getenv("TERM") == "dumb" {
		return p.choose(ctx, question, options)
	}
	done, err := terminal.Listen(terminal.Keys)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, done()) }()
	p.in.Discard(p.in.Buffered()) // Pasted lines must not answer the next question.

	var extra mcp.More
	if len(more) > 0 {
		extra = more[0]
	}
	l := newPicker(p.out, question, options, extra.All)
	if _, err := fmt.Fprintln(p.out); err != nil {
		return 0, err // Nobody can answer what they did not see.
	}
	l.update(func() {})
	terminal.OnPause(l.erase, func() { l.update(func() {}) })
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	go func() {
		for range resized {
			l.update(func() {})
		}
	}()
	defer func() {
		signal.Stop(resized)
		close(resized)
		terminal.OnPause(nil, nil)
		l.close()
	}()
	if extra.Refresh != nil {
		refreshing, stop := context.WithCancel(ctx)
		var refresh sync.WaitGroup
		refresh.Go(func() {
			extra.Refresh(refreshing, l.visible, func(lines []string) {
				l.update(func() { l.lines = lines }) // Those that show stay, whatever is typed.
			})
		})
		defer refresh.Wait() // What it changes is the caller's again.
		defer stop()
	}
	for {
		key, err := p.wait(ctx, p.readKey)
		switch {
		case err != nil:
			return 0, err
		case key == keyEnd:
			return 0, errNoInput
		case key == keyEscape:
			return 0, mcp.ErrBack
		case key == "\n" || key == "\r":
			if len(l.found) > 0 {
				return l.found[l.at], nil
			}
		default:
			l.update(func() { l.press(key) })
		}
	}
}

// readKey returns one letter, or the whole sequence of a key such as an arrow.
func (p prompt) readKey() (string, error) {
	first, _, err := p.in.ReadRune()
	if err != nil || string(first) != keyEscape {
		return string(first), err
	}
	// The rest of a sequence follows at once, while nothing follows Esc.
	if p.in.Buffered() == 0 && !terminal.Waiting(50*time.Millisecond) {
		return keyEscape, nil
	}
	second, _, err := p.in.ReadRune()
	if err != nil || second != '[' && second != 'O' {
		return "", err // Alt with a letter.
	}
	key := keyEscape + "[" // Some terminals send O for the arrows.
	for {
		next, _, err := p.in.ReadRune()
		if err != nil {
			return "", err
		}
		key += string(next)
		if next >= '@' && next <= '~' {
			return key, nil
		}
	}
}

// picker is the list on the screen. The cursor stays behind the last line of the question, and each
// drawing starts at the first one.
type picker struct {
	out      io.Writer
	above    []string // The lines of the question before the last one.
	question string
	lines    []string // The options, and then all.
	options  int      // How many of the lines show before anything is typed.

	sync.Mutex
	typed    string
	filtered bool
	found    []int // The lines that show.
	at       int   // The marked one in found.
	drawn    bool
	closed   bool

	shown   []int      // The lines on the screen, with the marked one first.
	visible chan []int // Has shown if it changed and nobody took it yet.
}

func newPicker(out io.Writer, question string, options, all []string) *picker {
	asked := strings.Split(question, "\n")
	last := len(asked) - 1
	l := &picker{out: out, above: asked[:last], question: asked[last],
		lines: slices.Concat(options, all), options: len(options),
		visible: make(chan []int, 1)}
	l.find()
	return l
}

func (l *picker) press(key string) {
	letters := []rune(key)
	switch {
	case key == keyUp:
		l.move(-1)
	case key == keyDown:
		l.move(1)
	case key == keyPageUp:
		l.move(-pickerPage)
	case key == keyPageDown:
		l.move(pickerPage)
	case key == keyClear:
		l.typed = ""
		l.find()
	case (key == "\x7f" || key == "\b") && l.typed != "":
		typed := []rune(l.typed)
		l.typed = string(typed[:len(typed)-1])
		l.find()
	case len(letters) == 1 && unicode.IsPrint(letters[0]):
		l.typed = strings.TrimLeft(l.typed+key, " ")
		l.find()
	}
}

func (l *picker) move(by int) {
	if !l.filtered {
		l.typed = "" // The number of another line.
	}
	l.at = max(0, min(l.at+by, len(l.found)-1))
}

// find follows what is typed. It marks the first line, or the first that starts with the text.
func (l *picker) find() {
	number, err := strconv.Atoi(l.typed)
	numbered := err == nil && number >= 1 && number <= l.options
	l.filtered = l.typed != "" && !numbered
	l.found, l.at = nil, 0
	from, to := 0, l.options
	if l.filtered && len(l.lines) > l.options {
		from, to = l.options, len(l.lines)
	}
	plain := func(text string) string {
		text = strings.ReplaceAll(strings.ToLower(text), "-", "") // "bluray" is Blu-ray,
		return strings.ReplaceAll(text, "no bluray", "noblu-ray") // but not "no Blu-ray".
	}
	typed, starts := plain(l.typed), false
	for i := from; i < to; i++ {
		line := plain(l.lines[i])
		if l.filtered && slices.ContainsFunc(strings.Fields(typed), func(word string) bool {
			return !strings.Contains(line, word)
		}) {
			continue
		}
		if l.filtered && !starts && strings.HasPrefix(line, typed) {
			starts, l.at = true, len(l.found)
		}
		l.found = append(l.found, i)
	}
	if numbered {
		l.at = number - 1
	}
}

// update makes a change and draws the list again.
func (l *picker) update(change func()) {
	l.Lock()
	defer l.Unlock()
	change()
	if l.closed {
		return
	}
	width, height := 80, 24
	if file, ok := l.out.(*os.File); ok {
		if w, h, err := term.GetSize(int(file.Fd())); err == nil && w > 0 && h > 0 {
			width, height = w, h
		}
	}
	rows := l.rows(width, min(height, pickerHeight)-len(l.above))
	l.tellVisible()
	head := l.head(width)
	text := l.cleared() + wrapOff
	for _, line := range l.above {
		text += line + "\n"
	}
	text += head
	l.drawn = true
	if len(rows) > 0 {
		text += "\n" + strings.Join(rows, "\n") + fmt.Sprintf("\x1b[%dA\r", len(rows)) + head
	}
	// The cursor goes back to where the typed text will be.
	if hint := l.hint(); hint != "" && len([]rune(head+hint)) < width {
		text += style.Dim(hint) + fmt.Sprintf("\x1b[%dD", len([]rune(hint)))
	}
	fmt.Fprint(l.out, text+wrapOn)
}

// tellVisible replaces what nobody took yet.
func (l *picker) tellVisible() {
	select {
	case <-l.visible:
	default:
	}
	l.visible <- l.shown
}

// hint says that typing also finds what the list does not show, until something is typed.
func (l *picker) hint() string {
	if l.typed != "" || len(l.lines) == l.options {
		return ""
	}
	return " type to filter, such as 4k x265 french"
}

func (l *picker) erase() {
	l.Lock()
	defer l.Unlock()
	fmt.Fprint(l.out, l.cleared())
}

// cleared takes back what was drawn and leaves the cursor where the next drawing starts.
func (l *picker) cleared() string {
	text := "\r"
	if l.drawn && len(l.above) > 0 {
		text += fmt.Sprintf("\x1b[%dA", len(l.above))
	}
	l.drawn = false
	return text + clearBelow
}

// close also takes back the empty line above the question.
func (l *picker) close() {
	l.Lock()
	defer l.Unlock()
	l.closed = true
	fmt.Fprint(l.out, l.cleared()+"\x1b[A")
}

// head is the question and what is typed, of which the end shows if there is no room.
func (l *picker) head(width int) string {
	text := l.question + " "
	if l.filtered {
		text += " filter: " + l.typed
	} else {
		text += l.typed
	}
	if letters := []rune(text); len(letters) >= width {
		return string(letters[len(letters)-width+1:])
	}
	return text
}

// rows is what fits below the question: the lines around the marked one, and the keys. Long lines
// go on in the next row if there is room for all of them, and otherwise only the marked one.
func (l *picker) rows(width, height int) []string {
	room := height - 3 // Without the question and the keys, which have an empty row above.
	if room < 1 {
		room = height - 1
	}
	if room < 1 {
		return nil
	}
	digits := max(2, len(strconv.Itoa(l.options)))
	indent := strings.Repeat(" ", digits+4)
	blocks, total := make([][]string, len(l.found)), 0
	for i, line := range l.found {
		start := indent
		if !l.filtered {
			start = fmt.Sprintf("  %*d  ", digits, i+1)
		}
		if i == l.at {
			start = ">" + start[1:]
		}
		for n, part := range wrap(l.lines[line], width-1-len(indent)) {
			if n > 0 {
				start = indent
			}
			blocks[i] = append(blocks[i], start+part)
		}
		total += len(blocks[i])
	}
	var rows []string
	first, shown := 0, len(blocks)
	if total <= room {
		rows = slices.Concat(blocks...)
	} else {
		marked := blocks[l.at][:min(len(blocks[l.at]), room)]
		shown = min(len(blocks), room-len(marked)+1)
		first = max(0, min(l.at-shown/2, len(blocks)-shown))
		for i := first; i < first+shown; i++ {
			if i == l.at {
				rows = append(rows, marked...)
			} else {
				rows = append(rows, blocks[i][0])
			}
		}
	}
	l.shown = nil
	if len(l.found) > 0 {
		l.shown = append(l.shown, l.found[l.at])
		l.shown = append(l.shown, l.found[first:first+shown]...)
	} else {
		rows = append(rows, indent+"nothing has this text")
	}
	if height > 4 {
		keys := pickerKeys
		if total > room {
			keys = fmt.Sprintf("%d of %d   ", l.at+1, len(l.found)) + keys
		}
		rows = append(rows, "", style.Dim(wrap(keys, width-1)[0]))
	}
	return rows
}

// wrap cuts text into rows of at most width letters, between words where it can.
func wrap(text string, width int) []string {
	width = max(width, 1)
	var rows []string
	letters := []rune(text)
	for len(letters) > width {
		end := width
		for end > 0 && letters[end] != ' ' {
			end--
		}
		if end == 0 {
			end = width
		}
		rows = append(rows, strings.TrimRight(string(letters[:end]), " "))
		letters = []rune(strings.TrimLeft(string(letters[end:]), " "))
	}
	return append(rows, string(letters))
}
