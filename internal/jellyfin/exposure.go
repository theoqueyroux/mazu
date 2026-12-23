package jellyfin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/theoqueyroux/projpira/internal/api"
)

// NIST SP 800-63B-4 asks for 15 characters when a password is the only factor.
const (
	minPasswordLength     = 15
	minDistinctCharacters = 6
)

// CheckExposure returns an error unless other machines may reach the server: its setup is
// finished, the given administrator password is strong and in use, and no enabled user can
// log in without one.
func (c *Client) CheckExposure(ctx context.Context, username, password string) error {
	var info struct{ StartupWizardCompleted bool }
	if err := c.api.Get(ctx, "/System/Info/Public", &info); err != nil {
		return err
	}
	if !info.StartupWizardCompleted {
		return errors.New("the setup of Jellyfin is not finished")
	}
	if err := checkPassword(username, password); err != nil {
		return err
	}
	accepted, err := c.accepts(ctx, username, password)
	if err != nil {
		return err
	}
	if !accepted {
		return fmt.Errorf("the password projpira knows for %s no longer works", username)
	}
	return c.checkOtherUsers(ctx, username)
}

func checkPassword(username, password string) error {
	if utf8.RuneCountInString(password) < minPasswordLength {
		return fmt.Errorf("the password needs at least %d characters", minPasswordLength)
	}
	distinct := map[rune]bool{}
	for _, character := range password {
		distinct[character] = true
	}
	if len(distinct) < minDistinctCharacters {
		return fmt.Errorf("the password needs %d different characters", minDistinctCharacters)
	}
	if strings.Contains(strings.ToLower(password), strings.ToLower(username)) {
		return errors.New("the password must not contain the user name")
	}
	return nil
}

func (c *Client) checkOtherUsers(ctx context.Context, username string) error {
	var users []struct {
		Name   string
		Policy struct{ IsDisabled bool }
	}
	if err := c.api.Get(ctx, "/Users", &users); err != nil {
		return err
	}
	for _, user := range users {
		if user.Policy.IsDisabled || strings.EqualFold(user.Name, username) {
			continue
		}
		// Jellyfin reports that every user has a password, so only a login tells.
		open, err := c.accepts(ctx, user.Name, "")
		if err != nil {
			return err
		}
		if open {
			return fmt.Errorf("the Jellyfin user %s has no password", user.Name)
		}
	}
	return nil
}

func (c *Client) accepts(ctx context.Context, username, password string) (bool, error) {
	token, err := authenticate(ctx, c.api.BaseURL, username, password)
	var status *api.StatusError
	if errors.As(err, &status) && status.Code == http.StatusUnauthorized {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	session := newAPI(c.api.BaseURL, token)
	return true, logout(ctx, &session)
}
