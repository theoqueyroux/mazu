// Package terminal keeps what somebody types while mazu works off the screen, and out of the answer
// to a later question and the prompt of the shell.
package terminal

import (
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Mode is how the terminal treats what is typed.
type Mode int

const (
	Shell  Mode = iota // As the shell left it: a line that shows.
	Hidden             // A line that does not show.
	Keys               // Every key at once, which does not show. Ctrl-C still interrupts.
)

// The process has one terminal, on standard input.
var state struct {
	sync.Mutex
	hushed        bool // Hush is in force: Hidden is the mode while nobody is asked.
	mode          Mode
	known         bool
	original      unix.Termios // Only valid if known.
	echo          bool         // ExpectEcho was called.
	pause, resume func()
}

// IsTerminal reports whether somebody can answer.
func IsTerminal() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// Waiting reports whether something typed is there to be read, or comes within the time.
func Waiting(within time.Duration) bool {
	input, limit := int(os.Stdin.Fd()), unix.NsecToTimeval(within.Nanoseconds())
	var set unix.FdSet
	set.Set(input)
	ready, err := unix.Select(input+1, &set, nil, nil, &limit) // Poll knows no terminals on macOS.
	return err == nil && ready > 0
}

// Hush hides and drops what is typed until restore, except for Listen. It does nothing unless both
// standard input and out are a terminal.
func Hush(out io.Writer) (restore func()) {
	file, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) || !IsTerminal() {
		return func() {}
	}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTSTP, syscall.SIGCONT, syscall.SIGQUIT)
	state.Lock()
	defer state.Unlock()
	state.hushed = true
	_ = change(Hidden) // Without it, mazu works all the same.
	go follow(signals)
	return func() {
		state.Lock()
		defer state.Unlock()
		_ = change(Shell) // It fails if the terminal is gone.
		signal.Stop(signals)
	}
}

// ExpectEcho makes the original modes show what is typed. Call it before Hush in a program that
// mazu started in its own place: up to v0.1.3, mazu left the terminal hidden for that one.
func ExpectEcho() {
	state.Lock()
	defer state.Unlock()
	state.echo = true
}

// Exec replaces this process and gives the terminal back first, as no deferred restore runs and the
// new program would take the hidden modes for the original ones. It only returns if it fails.
func Exec(program string, args ...string) error {
	state.Lock() // Until the end, so that no signal hides it again.
	defer state.Unlock()
	if state.known {
		_ = change(Shell)
	}
	return syscall.Exec(program, append([]string{program}, args...), os.Environ())
}

// Hushed reports whether Hush had an effect. Then ^C shows only at a question.
func Hushed() bool {
	state.Lock()
	defer state.Unlock()
	return state.hushed
}

// Listen drops what was typed so far and lets the user answer until done. Call it before the
// question shows, or it could drop the start of the answer.
func Listen(mode Mode) (done func() error, err error) {
	state.Lock()
	defer state.Unlock()
	if !IsTerminal() || mode == Shell && !state.hushed {
		return func() error { return nil }, nil
	}
	return func() error {
		state.Lock()
		defer state.Unlock()
		if state.hushed {
			return change(Hidden)
		}
		return change(Shell)
	}, change(mode)
}

// OnPause has pause called before Ctrl-Z stops mazu, and resume once it has the terminal again.
// Both can be nil.
func OnPause(pause, resume func()) {
	state.Lock()
	defer state.Unlock()
	state.pause, state.resume = pause, resume
}

// change also drops what was typed and not read. In the background it only takes note, as the
// terminal belongs to another program then and changing it would stop mazu.
func change(mode Mode) error {
	state.mode = mode
	if !foreground() {
		return nil
	}
	input := int(os.Stdin.Fd())
	if !state.known {
		original, err := unix.IoctlGetTermios(input, getModes)
		if err != nil {
			return err
		}
		state.original, state.known = *original, true
		if state.echo {
			state.original.Lflag |= unix.ECHO
		}
	}
	modes := state.original
	switch mode {
	case Hidden:
		modes.Lflag &^= unix.ECHO
	case Keys:
		modes.Lflag &^= unix.ECHO | unix.ICANON
		modes.Cc[unix.VMIN], modes.Cc[unix.VTIME] = 1, 0
	}
	return unix.IoctlSetTermios(input, setModesAndDrop, &modes)
}

func foreground() bool {
	group, err := unix.IoctlGetInt(int(os.Stdin.Fd()), unix.TIOCGPGRP)
	return err == nil && group == unix.Getpgrp()
}

// follow gives the terminal back while mazu is stopped, and before Ctrl-\ kills it.
func follow(signals chan os.Signal) {
	for received := range signals {
		state.Lock()
		switch received {
		case syscall.SIGTSTP:
			stop(signals)
			takeBack()
		case syscall.SIGCONT: // After `fg`, also of what ran in the background.
			takeBack()
		case syscall.SIGQUIT:
			_ = change(Shell)
			signal.Reset(syscall.SIGQUIT)
			_ = syscall.Kill(os.Getpid(), syscall.SIGQUIT)
		}
		state.Unlock()
	}
}

// stop does what Ctrl-Z does to a program that does not catch it, and returns when mazu goes on.
func stop(signals chan os.Signal) {
	if state.pause != nil {
		state.pause()
	}
	mode := state.mode
	_ = change(Shell)
	state.mode = mode
	// Go keeps its handler for SIGTSTP once that was caught. This signal stops mazu in the same way.
	_ = syscall.Kill(os.Getpid(), syscall.SIGTTOU)
	select {
	case <-signals:
	case <-time.After(time.Second): // The system ignores it where no shell could continue mazu.
	}
}

func takeBack() {
	if !foreground() {
		return
	}
	_ = change(state.mode)
	if state.resume != nil {
		state.resume()
	}
}
