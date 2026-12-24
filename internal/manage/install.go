package manage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/host"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
	"github.com/theoqueyroux/mazu/internal/tailscale"
)

// InstallOptions are the choices the user makes on the command line.
type InstallOptions struct {
	Media string
	// These are nil to keep the saved choice. Requests adds Radarr and Sonarr to Tailscale.
	Tailscale, Requests, LAN *bool
	// Login asks for a user name and password, instead of generating or keeping them.
	Login bool
	// byHand is a person without --media or --login, who is asked once for what has a default too.
	byHand bool
}

// Install checks the host, writes every file, downloads the images, wires the services
// together and starts listening. Running it again repairs an installation.
func (m *Manager) Install(ctx context.Context, options InstallOptions) error {
	if options.Login && !isTerminal() {
		return errors.New("--login asks for a password, so run it in a terminal")
	}
	if err := host.Check(ctx); err != nil {
		return err
	}
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	saved, err := m.store.Load()
	if err != nil && !errors.Is(err, config.ErrNotInstalled) {
		return err
	}
	options.byHand = options.Media == "" && !options.Login && !saved.Asked && isTerminal()
	plan, err := m.planAccess(ctx, options)
	if err != nil {
		return err
	}
	login, err := m.configure(ctx, options)
	if err != nil {
		return err
	}
	if options.byHand && options.Tailscale == nil && !saved.UsesTailnet() && tailscale.Installed() {
		wanted, err := m.agree(ctx, "tailscale   open jellyfin on your tailnet? [y/N] ")
		if err != nil {
			return err
		}
		options.Tailscale = &wanted
		if plan, err = m.planAccess(ctx, options); err != nil {
			return err
		}
	}
	configuration, err := m.closeAccess(ctx, plan)
	if err != nil {
		return err
	}
	if err := m.writeFiles(ctx, configuration); err != nil {
		return err
	}
	if err := systemd.Run(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := m.undoInterrupted(ctx); err != nil {
		return err
	}
	var result setup
	if err := m.whileHoldingDocker(ctx, func() (err error) {
		result, err = m.setUpServices(ctx, configuration, login, plan)
		return err
	}); err != nil {
		return err
	}
	if err := m.up(ctx); err != nil {
		return err
	}
	if err := m.openAccess(ctx, plan); err != nil {
		return err
	}
	// Only now, so that an install that was interrupted asks again.
	if options.byHand {
		if err := m.saveAsked(); err != nil {
			return err
		}
	}
	remaining := m.openTailnet(ctx, plan) + m.stillPublished(ctx) + result.solverProblem +
		m.explainPath()
	return m.finish(ctx, plan, result.hasIndexer, remaining)
}

func (m *Manager) saveAsked() error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	configuration.Asked = true
	return m.store.Save(configuration)
}

// finish says where to watch and how to go on, and last what the user still has to do.
func (m *Manager) finish(
	ctx context.Context, plan access, hasIndexer bool, remaining string,
) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	fmt.Fprint(m.out, "\nmazu is ready\n\n")
	m.printAccess(ctx, configuration)
	fmt.Fprintln(m.out)
	binary := underHome(m.paths.binary)
	m.printFact("connect", "claude mcp add --scope user mazu -- "+binary+" mcp")
	m.printFact("", "codex mcp add mazu -- "+binary+" mcp")
	m.printNext(configuration, plan, hasIndexer)
	_, err = fmt.Fprint(m.out, remaining)
	return err
}

// printNext lists the commands that the user may want now. Those that they need no more are left
// out: whoever chose a login or opened the tailnet knows how.
func (m *Manager) printNext(configuration config.Config, plan access, hasIndexer bool) {
	mazu := underHome(m.command())
	var steps [][2]string
	if configuration.Login.Generated() {
		steps = append(steps, [2]string{mazu + " install --login", "choose your own password"})
	}
	if !plan.usesTailnet() {
		about := "optional: jellyfin on your tailnet"
		if !tailscale.Installed() {
			steps = append(steps, [2]string{
				tailscale.DownloadPage, "recommended: tailscale, to watch away from home",
			})
			about = "after that: jellyfin on your tailnet"
		}
		steps = append(steps, [2]string{mazu + " install --tailscale", about})
	}
	if hasIndexer {
		steps = append(steps, [2]string{mazu + " get <title>", "download a film or series"})
	} else {
		steps = append(steps, [2]string{mazu + " indexer add <name>", "where to look for releases"})
	}
	width := 0
	for _, step := range steps {
		width = max(width, len(step[0]))
	}
	label := "next"
	for _, step := range steps {
		m.printFact(label, fmt.Sprintf("%-*s  %s", width, step[0], step[1]))
		label = ""
	}
}

// printAccess lists the pages that the user opened, the videos and the login.
func (m *Manager) printAccess(ctx context.Context, configuration config.Config) {
	pages := []string{"jellyfin"}
	if configuration.UsesTailnet() && configuration.OpensRequests() {
		pages = append(pages, "radarr", "sonarr")
	}
	tailnet, _ := servedOnTailnet(ctx) // Without an answer, only the addresses there are missing.
	private := !configuration.UsesTailnet() && configuration.LANAddress == "" && len(tailnet) == 0
	for _, name := range pages {
		label := name
		for _, address := range addresses(configuration, stack.ByName(name), tailnet) {
			if private {
				address += "  (only on this machine)"
			}
			m.printFact(label, address)
			label = ""
		}
	}
	m.printFact("videos", configuration.Media)
	m.printFact("user", configuration.Login.Username)
	if configuration.Login.Generated() {
		m.printFact("password", "cat "+underHome(m.store.PasswordFile()))
	}
}

func (m *Manager) printFact(label, value string) {
	fmt.Fprintf(m.out, "%-12s%s\n", label, value)
}

// underHome shortens a path for the user to read or paste into a shell.
func underHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if inside, ok := strings.CutPrefix(path, home+"/"); ok {
		return "~/" + inside
	}
	return path
}

// setup is what the user has to know once the services are set up.
type setup struct {
	solverProblem string // About FlareSolverr, or "".
	hasIndexer    bool
}

func (m *Manager) setUpServices(
	ctx context.Context, configuration config.Config, login *config.Login, plan access,
) (result setup, err error) {
	fmt.Fprintln(m.out, "downloading services")
	// Their digests are pinned, so one that is here needs no question to its registry.
	if err := m.compose(ctx, nil, "pull", "--policy", "missing"); err != nil {
		return result, err
	}
	if err := m.applyChanges(ctx); err != nil {
		return result, err
	}
	fmt.Fprintln(m.out, "starting services")
	release, err := m.startServices(ctx, configuration)
	if err != nil {
		return result, err
	}
	fmt.Fprintln(m.out, "connecting services")
	connect := func() error {
		if err := m.wire(ctx, configuration); err != nil {
			return err
		}
		result.solverProblem = m.connectSolver(ctx)
		result.hasIndexer = m.hasIndexer(ctx)
		if login != nil {
			if err := m.changeLogin(ctx, *login); err != nil {
				return fmt.Errorf("change the login, which `mazu install` finishes: %w", err)
			}
		}
		return m.checkExposure(ctx, plan)
	}
	return result, errors.Join(connect(), release())
}

// hasIndexer only decides what to tell the user, so a failure counts as none.
func (m *Manager) hasIndexer(ctx context.Context) bool {
	clients, err := m.clients()
	if err != nil {
		return false
	}
	added, err := clients.prowlarr.AddedIndexers(ctx)
	return err == nil && len(added) > 0
}

// applyChanges brings an existing installation to the images and files of this mazu.
// Services in use stay as they are.
func (m *Manager) applyChanges(ctx context.Context) error {
	targets, err := m.outdatedImages()
	if err != nil {
		return err
	}
	if len(targets) > 0 {
		if _, err := m.replaceImages(ctx, targets); err != nil {
			return err
		}
	}
	return m.refresh(ctx)
}

// otherUnits leaves out Jellyfin and what wakes for another service only.
func otherUnits() []string {
	var units []string
	for _, s := range stack.Services {
		if s.Client == "" && s.Name != "jellyfin" {
			units = append(units, s.Unit())
		}
	}
	return units
}

// configure saves the configuration, which it creates on the first install. Later it returns the
// login that the user wants instead of the current one, or nil.
func (m *Manager) configure(ctx context.Context, options InstallOptions) (*config.Login, error) {
	saved, err := m.store.Load()
	if errors.Is(err, config.ErrNotInstalled) {
		return nil, m.createConfiguration(ctx, options)
	}
	if err != nil {
		return nil, err
	}
	if options.Media != "" && media.Resolve(options.Media) != saved.Media {
		return nil, fmt.Errorf("media is already in %s and mazu never moves it; "+
			"run install without --media to keep that path", saved.Media)
	}
	saved.MediaLocation, err = m.checkDisk(ctx, saved, options.Media == "")
	if err != nil {
		return nil, err
	}
	if _, err := media.Prepare(saved.Media); err != nil {
		return nil, err
	}
	saved.AddKeys()
	if err := m.store.Save(saved); err != nil {
		return nil, err
	}
	generated := ""
	if options.byHand && saved.Login.Generated() {
		generated = saved.Login.Password
	} else if !options.Login {
		return nil, nil
	}
	login, err := m.askLogin(ctx, generated)
	if err != nil || login == saved.Login {
		return nil, err
	}
	return &login, nil
}

// checkDisk returns the location of the media directory. It also accepts one that the user emptied,
// on the same disk as before, and a copy on another disk if they agree, which only an install
// without --media may ask.
func (m *Manager) checkDisk(
	ctx context.Context, saved config.Config, mayAsk bool,
) (string, error) {
	checked := media.CheckDisk(saved.Media, saved.MediaID)
	if checked != nil && !errors.Is(checked, media.ErrNoMarker) {
		return "", checked
	}
	place, err := media.Find(saved.Media)
	if err != nil {
		return "", err
	}
	defer place.Close()
	if checked == nil && place.Location == saved.MediaLocation {
		return place.Location, nil
	}
	if checked == nil {
		err = m.acceptCopy(ctx, place, saved.Media, mayAsk)
	} else {
		err = m.setUpAgain(ctx, place, saved)
	}
	if err != nil {
		return "", err
	}
	// Running containers still have the directories that are gone.
	if err := m.down(ctx); err != nil {
		return "", err
	}
	return place.Location, media.CheckDisk(saved.Media, saved.MediaID)
}

// acceptCopy asks before mazu takes another disk with the same marker for its own, since
// `uninstall --all` would then delete the videos there.
func (m *Manager) acceptCopy(
	ctx context.Context, place *media.Place, path string, mayAsk bool,
) error {
	if !mayAsk || !isTerminal() {
		return fmt.Errorf("%s may be a copy: it is not where mazu was installed; mount the first "+
			"disk there,\nor run `mazu install` without --media in a terminal to use this one", path)
	}
	fmt.Fprintf(m.out, "%s may be a copy: it is not where mazu was installed.\n\n", path)
	m.printFact("disk", place.Source)
	m.printFact("mounted on", place.Point)
	fmt.Fprint(m.out, "\nIf you use it, `mazu uninstall --all` deletes the videos on THIS disk.\n")
	agreed, err := m.agree(ctx, "Use it from now on? [y/N] ")
	if err != nil {
		return err
	}
	if !agreed {
		return errors.New("nothing was changed; mount the first disk there and run " +
			"`mazu install` again")
	}
	return nil
}

func (m *Manager) setUpAgain(ctx context.Context, place *media.Place, saved config.Config) error {
	if err := m.acceptPlace(ctx, place, saved); err != nil {
		return err
	}
	if err := place.Create(); err != nil {
		return err
	}
	if err := place.Restore(saved.MediaID); err != nil {
		return err
	}
	fmt.Fprintf(m.out, "%s was emptied; setting it up again.\n", saved.Media)
	return nil
}

// acceptPlace refuses another disk than before, and asks where nothing tells which one it is.
func (m *Manager) acceptPlace(ctx context.Context, place *media.Place, saved config.Config) error {
	if saved.MediaLocation == "" || place.Location == "" {
		return m.confirmPlace(ctx, place, saved.Media,
			"has none of mazu's files. If its disk is mounted, mazu can set it up again")
	}
	if place.Location != saved.MediaLocation {
		return fmt.Errorf("%s is not on the disk that mazu was installed with; "+
			"mount the right one there and run `mazu install` again", saved.Media)
	}
	return nil
}

// createMedia creates path if it is missing. Where its disk may not be mounted, it asks about a
// path typed just now and refuses one given with --media, which must not ask.
func (m *Manager) createMedia(ctx context.Context, path string, typed bool) error {
	place, err := media.Find(path)
	if err != nil {
		return err
	}
	defer place.Close()
	unmounted, err := place.LooksUnmounted()
	if err != nil {
		return err
	}
	if unmounted && !typed {
		return fmt.Errorf("%s would be on the disk %s, mounted on %s, not on a disk of its own; "+
			"mount that disk and run this again,\nor run the install without --media in a terminal "+
			"to use this one", path, place.Source, place.Point)
	}
	if unmounted || typed && place.Missing() && place.Point == "/" {
		situation := "is empty. mazu can use it"
		if place.Missing() {
			situation = "does not exist. mazu can create it"
		}
		if err := m.confirmPlace(ctx, place, path, situation); err != nil {
			return err
		}
	}
	return place.Create()
}

func (m *Manager) confirmPlace(
	ctx context.Context, place *media.Place, path, situation string,
) error {
	if !isTerminal() {
		return fmt.Errorf("%s has none of mazu's files, so it may be the wrong disk; "+
			"run `mazu install` in a terminal to decide", path)
	}
	fmt.Fprintf(m.out, "%s %s\non the disk %s, mounted on %s.\n",
		path, situation, place.Source, place.Point)
	if place.Point == "/" {
		fmt.Fprintln(m.out, "That is the SYSTEM DISK. If you expected another one, answer no and "+
			"mount it first.")
	}
	agreed, err := m.agree(ctx, "Go on? [y/N] ")
	if err != nil {
		return err
	}
	if !agreed {
		return errors.New("nothing was created; mount the right disk or choose another directory")
	}
	return nil
}

func (m *Manager) createConfiguration(ctx context.Context, options InstallOptions) error {
	path, typed := options.Media, options.Media == ""
	if typed {
		asked, err := m.askMediaPath(ctx)
		if err != nil {
			return err
		}
		path = asked
	}
	path = media.Resolve(path)
	if err := media.CheckOutside(path, m.paths.data); err != nil {
		return err
	}
	if err := m.createMedia(ctx, path, typed); err != nil {
		return err
	}
	id, err := media.Prepare(path)
	if err != nil {
		return err
	}
	created := config.New(path, id)
	created.MediaLocation, err = media.Location(path)
	if err != nil {
		return err
	}
	if options.byHand || options.Login {
		created.Login, err = m.askLogin(ctx, created.Login.Password)
		if err != nil {
			return err
		}
	}
	return m.store.Save(created)
}

var errNoMediaPath = errors.New(
	"choose where videos are stored: mazu install --media <path>")

func (m *Manager) askMediaPath(ctx context.Context) (string, error) {
	if !isTerminal() {
		return "", errNoMediaPath
	}
	return newPrompt(m.out).ask(
		ctx, "videos      folder, such as /mnt/hdd/media: ")
}

func (m *Manager) writeFiles(ctx context.Context, configuration config.Config) error {
	if err := m.installBinary(); err != nil {
		return err
	}
	compose, err := stack.ComposeFile()
	if err != nil {
		return err
	}
	if err := files.Write(m.paths.compose(), compose, 0o644); err != nil {
		return err
	}
	if err := m.addMissingImages(); err != nil {
		return err
	}
	if err := m.createWakeDirectory(); err != nil {
		return err
	}
	for name, content := range configuration.EnvironmentFiles() {
		if err := files.Write(filepath.Join(m.paths.data, name), content, 0o600); err != nil {
			return err
		}
	}
	mounts, err := qbittorrent.MountSpec(configuration.Media)
	if err != nil {
		return err
	}
	if err := files.Write(m.paths.mounts, mounts, 0o644); err != nil {
		return err
	}
	units, err := m.units(ctx, configuration)
	if err != nil {
		return err
	}
	for name, content := range units {
		if err := files.Write(filepath.Join(m.paths.units, name), content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// createWakeDirectory lets the users of containers in, whatever the umask of the shell is.
func (m *Manager) createWakeDirectory() error {
	if err := os.MkdirAll(m.paths.wake(), 0o755); err != nil {
		return err
	}
	return os.Chmod(m.paths.wake(), 0o755)
}

func (m *Manager) installBinary() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	content, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	return files.Write(m.paths.binary, content, 0o755)
}

func (m *Manager) units(
	ctx context.Context, configuration config.Config,
) (map[string][]byte, error) {
	proxy, err := host.SocketProxy()
	if err != nil {
		return nil, err
	}
	dockerCommand, err := exec.LookPath("docker")
	if err != nil {
		return nil, err
	}
	point, err := media.MountPoint(configuration.Media)
	if err != nil {
		return nil, err
	}
	mount, err := systemd.MountUnit(ctx, point)
	if err != nil {
		return nil, err
	}
	compose := append([]string{dockerCommand}, m.composeArgs()...)
	return stack.Units(stack.Host{
		Binary:        m.paths.binary,
		Compose:       strings.Join(compose, " "),
		SocketProxy:   proxy,
		MediaMount:    mount,
		WakeDirectory: m.paths.wake(),
		LANAddress:    configuration.LANAddress,
	})
}
