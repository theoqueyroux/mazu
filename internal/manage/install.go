package manage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/host"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/style"
	"github.com/theoqueyroux/mazu/internal/supervisor"
	"github.com/theoqueyroux/mazu/internal/tailscale"
	"github.com/theoqueyroux/mazu/internal/terminal"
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
	// update is the update of mazu itself that this install belongs to, or nil. It asks nothing,
	// and leaves the versions of the services alone, so that the previous mazu can come back.
	update *selfUpdate
}

// Install checks the host, writes every file, downloads the images, wires the services
// together and starts listening. Running it again repairs an installation.
func (m *Manager) Install(ctx context.Context, options InstallOptions) error {
	if options.Login && !terminal.IsTerminal() {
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
	err = m.setUp(ctx, options)
	if err != nil && ctx.Err() != nil {
		return errors.New("interrupted; run `mazu install` again") // Whatever it cut off is no cause.
	}
	return err
}

// setUp is Install for a caller that has the lock.
func (m *Manager) setUp(ctx context.Context, options InstallOptions) error {
	saved, err := m.store.Load()
	if err != nil && !errors.Is(err, config.ErrNotInstalled) {
		return err
	}
	options.byHand = options.update == nil && options.Media == "" && !options.Login &&
		!saved.Asked && terminal.IsTerminal()
	plan, err := m.planAccess(ctx, options)
	if err != nil {
		return err
	}
	login, err := m.configure(ctx, options)
	if err != nil {
		return err
	}
	if options.byHand && options.Tailscale == nil && !saved.UsesTailnet() && tailscale.Installed() {
		wanted, err := m.agree(ctx, style.Label("tailscale")+"open jellyfin on your tailnet? [y/N] ")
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
	if options.update == nil {
		// From here on this mazu is the installed one, whatever an interrupted update wanted.
		if err := m.clearSelfUpdate(); err != nil {
			return err
		}
	}
	if err := m.writeFiles(ctx, configuration); err != nil {
		return err
	}
	if err := m.undoInterrupted(ctx); err != nil {
		return err
	}
	var result setup
	if err := m.whileHoldingDocker(ctx, func() (err error) {
		result, err = m.setUpServices(ctx, configuration, login, plan, options.update != nil)
		return err
	}); err != nil {
		return err
	}
	turn := m.up
	if options.update != nil && options.update.Off {
		turn = supervisor.Down // Connecting the services woke some sockets.
	}
	if err := turn(ctx); err != nil {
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
	remaining := m.openTailnet(ctx, plan) + m.stillPublished(ctx) + result.solverProblem
	if options.update != nil {
		_, err := fmt.Fprint(m.out, remaining)
		return err
	}
	return m.finish(ctx, plan, result.hasIndexer, remaining+m.explainPath())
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
				tailscale.HowToInstall(), "recommended: tailscale, to watch away from home",
			})
			about = "after that: jellyfin on your tailnet"
		}
		steps = append(steps, [2]string{mazu + " install --tailscale", about})
	}
	if hasIndexer {
		steps = append(steps, [2]string{mazu + " get <title>", "download a film or series"})
	} else {
		steps = append(steps, indexerSteps(mazu)...)
	}
	m.printSteps(steps)
}

// indexerSteps are for a user without any: they need the name before they can add one.
func indexerSteps(mazu string) [][2]string {
	return [][2]string{
		{mazu + " indexer search <text>", "first: find an indexer and its name"},
		{mazu + " indexer add <name>", "then: add it with that name"},
	}
}

// printSteps shows each command that comes next, and what it is for.
func (m *Manager) printSteps(steps [][2]string) { fmt.Fprint(m.out, listSteps(steps)) }

func listSteps(steps [][2]string) string {
	width := 0
	for _, step := range steps {
		width = max(width, len(step[0]))
	}
	text, label := "", "next"
	for _, step := range steps {
		text += style.Fact(label, fmt.Sprintf("%-*s  %s", width, step[0], step[1]))
		label = ""
	}
	return text
}

// printAccess lists the pages that the user opened, the videos and the login.
func (m *Manager) printAccess(ctx context.Context, configuration config.Config) {
	pages := []string{"jellyfin"}
	if configuration.UsesTailnet() && configuration.TailnetRequests {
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
	fmt.Fprint(m.out, style.Fact(label, value))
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

// setUpServices starts and connects the services. With keepVersions, it replaces none of them.
func (m *Manager) setUpServices(
	ctx context.Context, configuration config.Config, login *config.Login, plan access,
	keepVersions bool,
) (result setup, err error) {
	fmt.Fprintln(m.out, "downloading services")
	downloadPrograms, apply := m.downloadPrograms, m.applyChanges
	if keepVersions {
		downloadPrograms, apply = func(context.Context) error { return nil }, m.refresh
	}
	// Their digests are pinned, so one that is here needs no question to its registry.
	if err := parallel(
		func() error { return m.compose(ctx, nil, "pull", "--policy", "missing") },
		func() error { return downloadPrograms(ctx) },
	); err != nil {
		return result, err
	}
	if err := apply(ctx); err != nil {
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
		result.solverProblem = m.connectSolver(ctx, configuration)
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
	installed, wanted, err := m.imageVersions()
	if err != nil {
		return err
	}
	if targets := changedImages(installed, wanted); len(targets) > 0 {
		if _, err := m.replaceImages(ctx, targets); err != nil {
			return err
		}
	}
	if err := m.replacePrograms(ctx); err != nil {
		return err
	}
	return m.refresh(ctx)
}

// otherServices leaves out Jellyfin and what wakes for another service only.
func otherServices() []string {
	var services []string
	for _, s := range stack.Services {
		if s.Client == "" && s.Name != "jellyfin" {
			services = append(services, s.Name)
		}
	}
	return services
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
	if err := supervisor.Down(ctx); err != nil {
		return "", err
	}
	return place.Location, media.CheckDisk(saved.Media, saved.MediaID)
}

// acceptCopy asks before mazu takes another disk with the same marker for its own, since
// `uninstall --all` would then delete the videos there.
func (m *Manager) acceptCopy(
	ctx context.Context, place *media.Place, path string, mayAsk bool,
) error {
	if !mayAsk || !terminal.IsTerminal() {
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
	fmt.Fprintf(m.out, "%s was emptied; setting it up again\n", saved.Media)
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
	if !terminal.IsTerminal() {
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
	addHostChoices(&created)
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
	if !terminal.IsTerminal() {
		return "", errNoMediaPath
	}
	return newPrompt(m.out).askFolder(
		ctx, style.Label("videos")+"folder for downloads and videos, such as /mnt/hdd/media: ")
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
	if err := m.writeHostFiles(configuration); err != nil {
		return err
	}
	for name, content := range configuration.EnvironmentFiles() {
		if err := files.Write(filepath.Join(m.paths.data, name), content, 0o600); err != nil {
			return err
		}
	}
	return supervisor.Install(ctx, supervisor.Setup{
		Binary:        m.paths.binary,
		Compose:       m.composeArgs(),
		Media:         configuration.Media,
		WakeDirectory: m.paths.wake(),
		LANAddress:    configuration.LANAddress,
	})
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
