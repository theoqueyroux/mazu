package terminal

import "golang.org/x/sys/unix"

const (
	getModes        = unix.TIOCGETA
	setModesAndDrop = unix.TIOCSETAF
)
