package manage

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/theoqueyroux/pira/internal/config"
)

const minPasswordLength = 12

// plainName matches the user names that every service accepts.
var plainName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// Auth asks for a user name and a password and sets them in every service. It reads two
// lines when standard input is not a terminal.
func (m *Manager) Auth(ctx context.Context) error {
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	// Undoing an update after the change would bring back the old login.
	if err := m.undoInterrupted(ctx); err != nil {
		return err
	}
	login, err := m.askLogin(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintln(m.out, "Changing the login of every service...")
	if err := m.whileHolding(ctx, func() error {
		return m.changeLogin(ctx, configuration, login)
	}, serviceUnits()...); err != nil {
		return fmt.Errorf("%w\nrun `pira auth` again to finish the change", err)
	}
	_, err = fmt.Fprintf(m.out, "Log in to every service as %s.\n", login.Username)
	return err
}

func (m *Manager) changeLogin(
	ctx context.Context, configuration config.Config, login config.Login,
) error {
	if configuration.PreviousLogin != nil {
		// Only some services took the login of an interrupted change. Finish that first.
		if err := m.wire(ctx, configuration); err != nil {
			return err
		}
	}
	clients, err := newClients(configuration)
	if err != nil {
		return err
	}
	err = clients.jellyfin.CheckNameFree(ctx, configuration.Login.Username, login.Username)
	if err != nil {
		return err
	}
	previous := configuration.Login
	configuration.Login, configuration.PreviousLogin = login, &previous
	if err := m.store.Save(configuration); err != nil {
		return err
	}
	return m.wire(ctx, configuration)
}

func (m *Manager) askLogin(ctx context.Context) (config.Login, error) {
	prompt := newPrompt(m.out)
	username, err := prompt.ask(ctx, "User name: ")
	if err != nil {
		return config.Login{}, err
	}
	if !plainName.MatchString(username) {
		return config.Login{}, errors.New("use only letters, digits, '.', '_' and '-' in the name")
	}
	password, err := prompt.askSecretTwice(ctx, "Password")
	if err != nil {
		return config.Login{}, err
	}
	if len(password) < minPasswordLength {
		return config.Login{}, fmt.Errorf(
			"use a password of at least %d characters", minPasswordLength)
	}
	return config.Login{Username: username, Password: password}, nil
}

// changeLogins moves the two services that check the old login to the new one. The others
// take a new login with their API key, like any other setting.
func (m *Manager) changeLogins(
	ctx context.Context, clients clients, configuration config.Config,
) error {
	login, previous := configuration.Login, configuration.PreviousLogin
	if previous == nil {
		return nil
	}
	if err := clients.jellyfin.RenameAccount(
		ctx, previous.Username, login.Username, login.Password); err != nil {
		return err
	}
	if _, err := clients.qbittorrent.Torrents(ctx); err == nil {
		return nil
	}
	old, err := newDownloader(*previous)
	if err != nil {
		return err
	}
	if err := old.ChangeLogin(ctx, login.Username, login.Password); err != nil {
		return fmt.Errorf("change the qBittorrent login: %w", err)
	}
	return nil
}
