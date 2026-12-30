package gotify

import (
	"context"
	"errors"
	"strings"
)

// CurrentUser returns the user behind the credentials in use.
func (c *Client) CurrentUser(ctx context.Context) (*CurrentUser, error) {
	var out CurrentUser
	if err := c.do(ctx, "GET", "/current/user", nil, nil, &out, AuthClient); err != nil {
		return nil, err
	}
	return &out, nil
}

// Logout deletes the Gotify client behind the current client token, so the
// token stops working. It needs Options.ClientToken; Basic auth alone has no
// client to delete, so it returns an error without sending anything.
func (c *Client) Logout(ctx context.Context) error {
	if c.clientToken == "" {
		return errors.New("gotify: logout needs a ClientToken")
	}
	return c.do(ctx, "POST", "/auth/logout", nil, nil, nil, AuthClient)
}

// ChangePassword changes your own password. Needs elevation on Gotify 3.
func (c *Client) ChangePassword(ctx context.Context, newPassword string) error {
	if newPassword == "" {
		return errors.New("gotify: password must not be empty")
	}
	return c.do(ctx, "POST", "/current/user/password", nil, map[string]string{"pass": newPassword}, nil, AuthElevated)
}

// Users lists all users. Admin only; needs elevation on Gotify 3.
func (c *Client) Users(ctx context.Context) ([]User, error) {
	var out []User
	if err := c.do(ctx, "GET", "/user", nil, nil, &out, AuthElevated); err != nil {
		return nil, err
	}
	if out == nil {
		out = []User{}
	}
	return out, nil
}

// User returns one user. Admin only; needs elevation on Gotify 3.
func (c *Client) User(ctx context.Context, id int64) (*User, error) {
	p, err := idPath("/user/%s", id)
	if err != nil {
		return nil, err
	}
	var out User
	if err := c.do(ctx, "GET", p, nil, nil, &out, AuthElevated); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateUser creates a user. With credentials this needs an admin user and, on
// Gotify 3, elevation. A client with no credentials at all makes a public
// sign-up, which works only when the server has registration on
// (ServerInfo.Register) and can't create an admin.
func (c *Client) CreateUser(ctx context.Context, u CreateUserParams) (*User, error) {
	a := AuthElevated
	if c.basic == "" && c.clientToken == "" {
		a = AuthNone
	}
	var out User
	if err := c.do(ctx, "POST", "/user", nil, u, &out, a); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateUserParams updates a user. Admin is replaced, so false makes the user a
// non-admin. Admin only; needs elevation on Gotify 3.
func (c *Client) UpdateUser(ctx context.Context, id int64, u UpdateUserParams) (*User, error) {
	p, err := idPath("/user/%s", id)
	if err != nil {
		return nil, err
	}
	var out User
	if err := c.do(ctx, "POST", p, nil, u, &out, AuthElevated); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteUser deletes a user. Admin only; needs elevation on Gotify 3.
func (c *Client) DeleteUser(ctx context.Context, id int64) error {
	p, err := idPath("/user/%s", id)
	if err != nil {
		return err
	}
	return c.do(ctx, "DELETE", p, nil, nil, nil, AuthElevated)
}

// Plugins lists the installed plugins.
func (c *Client) Plugins(ctx context.Context) ([]Plugin, error) {
	var out []Plugin
	if err := c.do(ctx, "GET", "/plugin", nil, nil, &out, AuthClient); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Plugin{}
	}
	return out, nil
}

// EnablePlugin enables a plugin.
func (c *Client) EnablePlugin(ctx context.Context, id int64) error {
	p, err := idPath("/plugin/%s/enable", id)
	if err != nil {
		return err
	}
	return c.do(ctx, "POST", p, nil, nil, nil, AuthClient)
}

// DisablePlugin disables a plugin.
func (c *Client) DisablePlugin(ctx context.Context, id int64) error {
	p, err := idPath("/plugin/%s/disable", id)
	if err != nil {
		return err
	}
	return c.do(ctx, "POST", p, nil, nil, nil, AuthClient)
}

// PluginConfig returns a plugin's config as YAML text.
func (c *Client) PluginConfig(ctx context.Context, id int64) (string, error) {
	p, err := idPath("/plugin/%s/config", id)
	if err != nil {
		return "", err
	}
	_, body, err := c.send(ctx, "GET", p, nil, nil, "", AuthClient)
	return string(body), err
}

// UpdatePluginConfig replaces a plugin's config with this YAML text.
func (c *Client) UpdatePluginConfig(ctx context.Context, id int64, yaml string) error {
	p, err := idPath("/plugin/%s/config", id)
	if err != nil {
		return err
	}
	_, _, err = c.send(ctx, "POST", p, nil, strings.NewReader(yaml), "application/x-yaml", AuthClient)
	return err
}

// PluginDisplay returns a plugin's display text (Markdown).
func (c *Client) PluginDisplay(ctx context.Context, id int64) (string, error) {
	p, err := idPath("/plugin/%s/display", id)
	if err != nil {
		return "", err
	}
	var out string
	err = c.do(ctx, "GET", p, nil, nil, &out, AuthClient)
	return out, err
}

// Health returns the server health. A 500 still returns the body, so you can
// see which part is red. No credential is sent.
func (c *Client) Health(ctx context.Context) (*Health, error) {
	var out Health
	if err := c.do(ctx, "GET", "/health", nil, nil, &out, AuthNone, 500); err != nil {
		return nil, err
	}
	return &out, nil
}

// Version returns the server version. No credential is sent.
func (c *Client) Version(ctx context.Context) (*VersionInfo, error) {
	var out VersionInfo
	if err := c.do(ctx, "GET", "/version", nil, nil, &out, AuthNone); err != nil {
		return nil, err
	}
	return &out, nil
}

// Info returns which features the server has on: registration, local auth,
// OIDC. Gotify 3+ (404 before). No credential is sent.
func (c *Client) Info(ctx context.Context) (*ServerInfo, error) {
	var out ServerInfo
	if err := c.do(ctx, "GET", "/gotifyinfo", nil, nil, &out, AuthNone); err != nil {
		return nil, err
	}
	return &out, nil
}
