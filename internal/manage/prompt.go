package manage

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	fmt.Fprint(p.out, question)
	type answer struct {
		line string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, err := p.in.ReadString('\n')
		answers <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case given := <-answers:
		if given.err != nil {
			return "", errNoInput
		}
		return strings.TrimRight(given.line, "\r\n"), nil
	}
}

// askSecret hides what the user types.
func (p prompt) askSecret(ctx context.Context, question string) (secret string, err error) {
	if !isTerminal() {
		return p.ask(ctx, "")
	}
	if err := setEcho("-echo"); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, setEcho("echo")) }()
	secret, err = p.ask(ctx, question+": ")
	fmt.Fprintln(p.out)
	return secret, err
}

// askSecretTwice also makes sure that they typed what they meant.
func (p prompt) askSecretTwice(ctx context.Context, question string) (string, error) {
	secret, err := p.askSecret(ctx, question)
	if err != nil || !isTerminal() {
		return secret, err
	}
	repeated, err := p.askSecret(ctx, question+" again")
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

func setEcho(mode string) error {
	command := exec.Command("stty", mode)
	command.Stdin = os.Stdin
	if err := command.Run(); err != nil {
		return fmt.Errorf("stty %s: %w", mode, err)
	}
	return nil
}
