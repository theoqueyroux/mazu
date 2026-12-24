package tailscale

import "os/exec"

// HowToInstall says how to get Tailscale.
func HowToInstall() string {
	if _, err := exec.LookPath("brew"); err == nil {
		return "brew install --cask tailscale-app"
	}
	return "https://tailscale.com/download/mac"
}

const howToJoin = "open the Tailscale app and log in:\n  open -a Tailscale"

// environment makes the program of the app work as the CLI, for those who did not install that.
func environment() []string { return []string{"TAILSCALE_BE_CLI=1"} }
