package manage

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// command is what the user types to run mazu, which many systems do not find by its name.
func (m *Manager) command() string {
	if m.isOnPath() {
		return "mazu"
	}
	return m.paths.binary
}

func (m *Manager) isOnPath() bool {
	found, err := exec.LookPath("mazu")
	return err == nil && found == m.paths.binary
}

// explainPath returns how the user makes `mazu` work as a command, or "". Their shell's files are
// theirs to change.
func (m *Manager) explainPath() string {
	if m.isOnPath() {
		return ""
	}
	const start = "\nTo type just `mazu`, "
	if _, err := os.Stat("/etc/NIXOS"); err == nil {
		return start + "add this to your NixOS configuration, rebuild and log in again:\n" +
			"  environment.localBinInPath = true;\n"
	}
	var line string
	switch filepath.Base(os.Getenv("SHELL")) {
	case "bash":
		line = `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc`
	case "zsh":
		line = `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc`
	case "fish":
		line = "fish_add_path ~/.local/bin"
	default:
		return fmt.Sprintf("%sput %s first in the PATH of your shell.\n",
			start, filepath.Dir(m.paths.binary))
	}
	return start + "run this once and open a new terminal:\n  " + line + "\n"
}
