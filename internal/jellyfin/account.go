package jellyfin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// RenameAccount gives the account called from the name to and a new password. It accepts
// an account that already has the new name, so an interrupted change can be repeated.
func (c *Client) RenameAccount(ctx context.Context, from, to, password string) error {
	var users []map[string]any
	if err := c.api.Get(ctx, "/Users", &users); err != nil {
		return err
	}
	account := findUser(users, to)
	if account == nil {
		account = findUser(users, from)
	}
	if account == nil {
		return fmt.Errorf("no Jellyfin user is called %s or %s", from, to)
	}
	query := "?userId=" + url.QueryEscape(fmt.Sprint(account["Id"]))
	if account["Name"] != to {
		account["Name"] = to
		if err := c.api.Do(ctx, http.MethodPost, "/Users"+query, account, nil); err != nil {
			return fmt.Errorf("rename the Jellyfin user: %w", err)
		}
	}
	body := map[string]string{"NewPw": password}
	if err := c.api.Do(ctx, http.MethodPost, "/Users/Password"+query, body, nil); err != nil {
		return fmt.Errorf("change the Jellyfin password: %w", err)
	}
	return nil
}

func findUser(users []map[string]any, name string) map[string]any {
	for _, user := range users {
		if user["Name"] == name {
			return user
		}
	}
	return nil
}

// CheckNameFree reports an error if another account than from is called to already.
func (c *Client) CheckNameFree(ctx context.Context, from, to string) error {
	var users []struct{ Name string }
	if err := c.api.Get(ctx, "/Users", &users); err != nil {
		return err
	}
	for _, user := range users {
		if strings.EqualFold(user.Name, to) && !strings.EqualFold(user.Name, from) {
			return fmt.Errorf("another Jellyfin user is called %s; choose another name", to)
		}
	}
	return nil
}

// SetUp creates the administrator of a new server, which it must have before anyone reaches it.
func SetUp(ctx context.Context, baseURL, username, password string) error {
	client := newAPI(baseURL, "")
	// Jellyfin makes the account when it is asked for.
	if err := client.Get(ctx, "/Startup/User", nil); err != nil {
		return err
	}
	account := map[string]string{"Name": username, "Password": password}
	if err := client.Do(ctx, http.MethodPost, "/Startup/User", account, nil); err != nil {
		return err
	}
	return client.Do(ctx, http.MethodPost, "/Startup/Complete", nil, nil)
}

// Refresh looks for new files in every library. It does not wait.
func (c *Client) Refresh(ctx context.Context) error {
	return c.api.Do(ctx, http.MethodPost, "/Library/Refresh", nil, nil)
}
