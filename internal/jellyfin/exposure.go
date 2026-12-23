package jellyfin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/theoqueyroux/projpira/internal/api"
)

// CheckExposure returns an error unless other machines may reach the server: its setup is
// finished, the given administrator password is in use, and no enabled user can log in
// without one.
func (c *Client) CheckExposure(ctx context.Context, username, password string) error {
	var info struct{ StartupWizardCompleted bool }
	if err := c.api.Get(ctx, "/System/Info/Public", &info); err != nil {
		return err
	}
	if !info.StartupWizardCompleted {
		return errors.New("the setup of Jellyfin is not finished")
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
