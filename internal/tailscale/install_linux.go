package tailscale

// HowToInstall says how to get Tailscale.
func HowToInstall() string { return "https://tailscale.com/download/linux" }

const howToJoin = "run:\n  sudo tailscale up"

// environment adds nothing for the CLI.
func environment() []string { return nil }
