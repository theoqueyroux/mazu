package manage

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

var errNoInput = errors.New("the input ended early")

// mistake is an answer that the user can correct.
type mistake string

func (m mistake) Error() string { return string(m) }

// prompt asks questions on the terminal, or takes one answer per line from a pipe.
type prompt struct {
	in  *bufio.Reader
	out io.Writer
}

func newPrompt(out io.Writer) prompt {
	return prompt{in: bufio.NewReader(os.Stdin), out: out}
}

// ask returns one line, or an error as soon as the user interrupts it.
func (p prompt) ask(ctx context.Context, question string) (string, error) {
	if _, err := fmt.Fprint(p.out, question); err != nil {
		return "", err // Nobody can answer what they did not see.
	}
	line, err := p.wait(ctx, func() (string, error) { return p.in.ReadString('\n') })
	if errors.Is(err, errNoInput) {
		fmt.Fprintln(p.out) // Ctrl-D leaves the cursor behind the question.
	}
	return strings.TrimRight(line, "\r\n"), err
}

// wait returns the line that read gives, or an error as soon as the user interrupts it.
func (p prompt) wait(ctx context.Context, read func() (string, error)) (string, error) {
	type answer struct {
		line string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, err := read()
		answers <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case given := <-answers:
		if given.err != nil {
			return "", errNoInput
		}
		return given.line, nil
	}
}

// choose lists the options and returns the index of the one that the user takes, by its number or
// its text. Enter takes the first.
func (p prompt) choose(ctx context.Context, question string, options []string) (int, error) {
	fmt.Fprintf(p.out, "\n%s\n", question)
	for i, option := range options {
		fmt.Fprintf(p.out, "  %2d  %s\n", i+1, option)
	}
	for {
		answer, err := p.ask(ctx, "Number, or Enter for 1: ")
		if err != nil {
			return 0, err
		}
		answer = strings.TrimSpace(answer)
		if answer == "" {
			return 0, nil
		}
		if number, err := strconv.Atoi(answer); err == nil && number >= 1 && number <= len(options) {
			return number - 1, nil
		}
		index := slices.IndexFunc(options, func(option string) bool {
			return strings.EqualFold(option, answer)
		})
		if index >= 0 {
			return index, nil
		}
		fmt.Fprintf(p.out, "Type a number from 1 to %d.\n", len(options))
	}
}

// askSecret hides what the user types.
func (p prompt) askSecret(ctx context.Context, question string) (secret string, err error) {
	if !isTerminal() {
		return p.ask(ctx, "")
	}
	if err := setTerminal("-echo"); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, setTerminal("echo")) }()
	secret, err = p.ask(ctx, question+": ")
	if err == nil {
		fmt.Fprintln(p.out)
	}
	return secret, err
}

// askSecretTwice also makes sure that they typed what they meant.
func (p prompt) askSecretTwice(ctx context.Context, question string) (string, error) {
	secret, err := p.askSecret(ctx, question)
	if err != nil || secret == "" || !isTerminal() {
		return secret, err
	}
	repeated, err := p.askSecret(ctx, "            the same again")
	if err == nil && repeated != secret {
		err = mistake("the two answers differ")
	}
	return secret, err
}

func isTerminal() bool {
	command := exec.Command("tty", "-s")
	command.Stdin = os.Stdin
	return command.Run() == nil
}

func setTerminal(modes ...string) error {
	command := exec.Command("stty", modes...)
	command.Stdin = os.Stdin
	if err := command.Run(); err != nil {
		return fmt.Errorf("stty %s: %w", strings.Join(modes, " "), err)
	}
	return nil
}

func (m *Manager) agree(ctx context.Context, question string) (bool, error) {
	answer, err := newPrompt(m.out).ask(ctx, question)
	agreed := []string{"y", "yes"}
	return slices.Contains(agreed, strings.ToLower(strings.TrimSpace(answer))), err
}
