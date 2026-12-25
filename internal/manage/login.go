package manage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"unicode/utf8"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/style"
)

const minPasswordLength = 6

// plainName matches the user names that every service accepts. qBittorrent needs three characters.
var plainName = regexp.MustCompile(`^[A-Za-z0-9._-]{3,64}$`)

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
	ctx context.Context, prompt prompt, generated string,
) (config.Login, error) {
	username, err := prompt.ask(ctx, style.Label("user")+"name for your login: ")
	if err != nil {
		return config.Login{}, err
	}
	if username == "" {
		return config.Login{}, mistake("type a user name")
	}
	if !plainName.MatchString(username) {
		return config.Login{}, mistake(
			"use at least 3 characters in the name, only letters, digits, '.', '_' and '-'")
	}
	question := style.Label("password") + fmt.Sprintf("at least %d characters", minPasswordLength)
	if generated != "" {
		question += ", or enter for a generated one"
	}
	password, err := prompt.askSecretTwice(ctx, question)
	if err != nil {
		return config.Login{}, err
	}
	password = cmp.Or(password, generated)
	if utf8.RuneCountInString(password) < minPasswordLength {
		return config.Login{}, mistake(fmt.Sprintf(
			"use a password of at least %d characters", minPasswordLength))
	}
	return config.Login{Username: username, Password: password}, nil
}

// askLogin asks until the answers fit. Without a password it takes the generated one, if any.
func (m *Manager) askLogin(ctx context.Context, generated string) (config.Login, error) {
	for {
		login, err := askLoginOnce(ctx, newPrompt(m.out), generated)
		wrong, ok := errors.AsType[mistake](err)
		if !ok {
			return login, err
		}
		fmt.Fprintf(m.out, "%v; try again\n", wrong)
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
