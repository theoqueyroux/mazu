package terminal

import "golang.org/x/sys/unix"

const (
	getModes        = unix.TCGETS
	setModesAndDrop = unix.TCSETSF
)
