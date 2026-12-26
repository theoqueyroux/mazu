package terminal

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

const askingVariable = "MAZU_TEST_ASKING"

// What was typed before a question such as "delete all videos?" must never answer it.
func TestEarlierKeysAnswerNothing(t *testing.T) {
	if os.Getenv(askingVariable) != "" {
		answerOnce()
	}
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer keyboard.Close()
	number, err := unix.IoctlGetInt(int(keyboard.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(int(keyboard.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	screen, err := os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer screen.Close()
	if _, err := keyboard.WriteString("early\n"); err != nil {
		t.Fatal(err)
	}

	child := exec.Command(os.Args[0], "-test.run=^TestEarlierKeysAnswerNothing$")
	child.Env = append(os.Environ(), askingVariable+"=1")
	child.Stdin = screen
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewReader(output)
	if line, _ := lines.ReadString('\n'); line != "question\n" {
		t.Fatalf("the child said %q", line)
	}
	if _, err := keyboard.WriteString("late\n"); err != nil {
		t.Fatal(err)
	}
	answer, _ := lines.ReadString('\n')
	_ = child.Wait()
	if strings.TrimSpace(answer) != "late" {
		t.Errorf("the answer was %q", answer)
	}
}

func answerOnce() {
	if _, err := Listen(Hidden); err != nil {
		panic(err)
	}
	os.Stdout.WriteString("question\n")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	os.Stdout.WriteString(line)
	os.Exit(0)
}
