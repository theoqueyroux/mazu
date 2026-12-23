package manage

import (
	"context"
	"errors"
	"fmt"
	"regexp"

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

func askLogin(ctx context.Context, prompt prompt) (config.Login, error) {
	username, err := prompt.ask(ctx, "User name: ")
	if err != nil {
		return config.Login{}, err
	}
	if !plainName.MatchString(username) {
		return config.Login{}, mistake("use only letters, digits, '.', '_' and '-' in the name")
	}
	password, err := prompt.askSecretTwice(ctx, fmt.Sprintf(
		"Password, at least %d characters", minPasswordLength))
	if err != nil {
		return config.Login{}, err
	}
	if len(password) < minPasswordLength {
		return config.Login{}, mistake(fmt.Sprintf(
			"use a password of at least %d characters", minPasswordLength))
	}
	return config.Login{Username: username, Password: password}, nil
}

// askFirstLogin keeps generated where nobody can answer.
func (m *Manager) askFirstLogin(
	ctx context.Context, generated config.Login,
) (config.Login, error) {
	if !isTerminal() {
		return generated, nil
	}
	fmt.Fprintln(m.out, "Choose one login for every service.")
	return m.askValidLogin(ctx)
}

// askNewLogin returns nil to keep the current login, which is also what no terminal means.
func (m *Manager) askNewLogin(ctx context.Context, username string) (*config.Login, error) {
	if !isTerminal() {
		return nil, nil
	}
	question := fmt.Sprintf("Every service has the login %s. "+
		"Press Enter to keep it, or type \"new\" to change it: ", username)
	answer, err := newPrompt(m.out).ask(ctx, question)
	if err != nil || answer != "new" {
		return nil, err
	}
	login, err := m.askValidLogin(ctx)
	return &login, err
}

// askValidLogin asks until the answers fit.
func (m *Manager) askValidLogin(ctx context.Context) (config.Login, error) {
	for {
		login, err := askLogin(ctx, newPrompt(m.out))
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
