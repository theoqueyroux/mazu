package manage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"unicode/utf8"

	"github.com/theoqueyroux/mazu/internal/config"
)

const minPasswordLength = 12

// plainName matches the user names that every service accepts.
var plainName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// changeLogin gives every service another login, after wire has finished an interrupted change.
// A rerun of wire completes it.
func (m *Manager) changeLogin(ctx context.Context, login config.Login) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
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

func askLoginOnce(
	ctx context.Context, prompt prompt, current config.Login,
) (config.Login, error) {
	username, err := prompt.ask(ctx, fmt.Sprintf("user        [%s] ", current.Username))
	if err != nil {
		return config.Login{}, err
	}
	username = cmp.Or(username, current.Username)
	if !plainName.MatchString(username) {
		return config.Login{}, mistake("use only letters, digits, '.', '_' and '-' in the name")
	}
	question := fmt.Sprintf("password    at least %d characters", minPasswordLength)
	if current.Password != "" {
		question += ", or enter for a generated one"
	}
	password, err := prompt.askSecretTwice(ctx, question)
	if err != nil {
		return config.Login{}, err
	}
	password = cmp.Or(password, current.Password)
	if utf8.RuneCountInString(password) < minPasswordLength {
		return config.Login{}, mistake(fmt.Sprintf(
			"use a password of at least %d characters", minPasswordLength))
	}
	return config.Login{Username: username, Password: password}, nil
}

// askLogin asks until the answers fit. Enter keeps what current has.
func (m *Manager) askLogin(ctx context.Context, current config.Login) (config.Login, error) {
	for {
		login, err := askLoginOnce(ctx, newPrompt(m.out), current)
		wrong, ok := errors.AsType[mistake](err)
		if !ok {
			return login, err
		}
		fmt.Fprintf(m.out, "%v. Try again.\n", wrong)
	}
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
