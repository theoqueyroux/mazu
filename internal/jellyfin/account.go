package jellyfin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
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
