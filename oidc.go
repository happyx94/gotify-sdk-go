package gotify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
)

// PKCE is a code verifier and its S256 challenge (RFC 7636), used by the OIDC
// login for apps.
type PKCE struct {
	// CodeVerifier stays private until the token exchange. 43 characters.
	CodeVerifier string
	// CodeChallenge is base64url(SHA-256(CodeVerifier)), sent when the login starts.
	CodeChallenge string
}

// NewPKCE returns a fresh verifier (32 random bytes) and its S256 challenge.
func NewPKCE() (PKCE, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return PKCE{}, fmt.Errorf("gotify: reading random bytes: %w", err)
	}
	v := base64.RawURLEncoding.EncodeToString(b)
	return PKCE{CodeVerifier: v, CodeChallenge: s256(v)}, nil
}

// PKCEChallenge returns the S256 challenge for a verifier. The verifier must
// be 43 to 128 characters of A-Z a-z 0-9 - . _ ~ (RFC 7636).
func PKCEChallenge(codeVerifier string) (string, error) {
	if err := checkVerifier(codeVerifier); err != nil {
		return "", err
	}
	return s256(codeVerifier), nil
}

func s256(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func checkVerifier(v string) error {
	if len(v) < 43 || len(v) > 128 {
		return errors.New("gotify: code verifier must be 43 to 128 characters of A-Z a-z 0-9 - . _ ~ (RFC 7636)")
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~'
		if !ok {
			return errors.New("gotify: code verifier must be 43 to 128 characters of A-Z a-z 0-9 - . _ ~ (RFC 7636)")
		}
	}
	return nil
}

// OIDCLoginParams starts an OIDC login for an app.
type OIDCLoginParams struct {
	// Name of the client the server creates, as shown in the web UI.
	Name string
	// RedirectURI is where the identity provider sends the browser back, for
	// example "myapp://oidc/callback" or "http://127.0.0.1:8765/callback". It
	// must be registered at the provider, usually with the exact port.
	RedirectURI string
	// CodeVerifier is your own PKCE verifier. Left empty, a fresh one is made.
	CodeVerifier string
}

// OIDCLogin is a started login. Open AuthorizeURL in a browser, then pass State
// and CodeVerifier to CompleteOIDCLogin.
type OIDCLogin struct {
	AuthorizeURL string
	State        string
	// CodeVerifier must be kept private.
	CodeVerifier string
}

// OIDCCompleteParams finishes an OIDC login. Set Code, or CallbackURL to the
// whole redirect URL, not both.
type OIDCCompleteParams struct {
	State        string
	CodeVerifier string
	// Code is the code query value from the redirect.
	Code string
	// CallbackURL is the whole redirect. Its state must match State, and an
	// error from the identity provider returns an *OIDCCallbackError.
	CallbackURL string
}

// OIDCLoginResult is the answer to a finished login.
type OIDCLoginResult struct {
	// Token is a new client token.
	Token string `json:"token"`
	User  User   `json:"user"`
}

// OIDCCallbackError means the redirect back from the identity provider was
// refused before anything was sent to Gotify: its state did not match the
// login, or the provider sent an error (for example access_denied).
type OIDCCallbackError struct {
	// StateMismatch is true when the redirect's state was not the login's.
	// The provider fields are then empty, since the redirect can't be trusted.
	StateMismatch bool
	// OAuthError is the provider's error code, when it sent one.
	OAuthError string
	// OAuthErrorDescription is the provider's error_description, when it sent one.
	OAuthErrorDescription string
}

func (e *OIDCCallbackError) Error() string {
	if e.StateMismatch {
		return "gotify: OIDC callback state does not match the login"
	}
	msg := "gotify: OIDC login failed: " + e.OAuthError
	if e.OAuthErrorDescription != "" {
		msg += ": " + e.OAuthErrorDescription
	}
	return msg
}

const (
	oidcAuthorizePath = "/auth/oidc/external/authorize"
	oidcTokenPath     = "/auth/oidc/external/token"
)

// BeginOIDCLogin starts the OIDC login for a native, desktop or CLI app (POST
// /auth/oidc/external/authorize, Gotify 3.2+). It works only when the server
// has OIDC on; otherwise the error matches ErrNotFound. Sends no credential.
func (c *Client) BeginOIDCLogin(ctx context.Context, p OIDCLoginParams) (*OIDCLogin, error) {
	if p.Name == "" {
		return nil, errors.New("gotify: name is required")
	}
	if p.RedirectURI == "" {
		return nil, errors.New("gotify: redirect URI is required")
	}
	if u, err := url.Parse(p.RedirectURI); err != nil || u.Scheme == "" {
		return nil, errors.New("gotify: redirect URI must be an absolute URL, for example myapp://oidc/callback")
	}
	verifier := p.CodeVerifier
	var challenge string
	if verifier == "" {
		pk, err := NewPKCE()
		if err != nil {
			return nil, err
		}
		verifier, challenge = pk.CodeVerifier, pk.CodeChallenge
	} else {
		var err error
		if challenge, err = PKCEChallenge(verifier); err != nil {
			return nil, err
		}
	}
	in := map[string]string{"name": p.Name, "redirect_uri": p.RedirectURI, "code_challenge": challenge}
	var out struct {
		AuthorizeURL *string `json:"authorize_url"`
		State        *string `json:"state"`
	}
	if err := c.do(ctx, "POST", oidcAuthorizePath, nil, in, &out, AuthNone); err != nil {
		return nil, err
	}
	if out.AuthorizeURL == nil || *out.AuthorizeURL == "" || out.State == nil || *out.State == "" {
		return nil, &Error{Status: 200, Method: "POST", Path: oidcAuthorizePath, Description: "no authorize_url or state in the answer"}
	}
	if u, err := url.Parse(*out.AuthorizeURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, &Error{Status: 200, Method: "POST", Path: oidcAuthorizePath, Description: "authorize_url is not an http or https URL"}
	}
	return &OIDCLogin{AuthorizeURL: *out.AuthorizeURL, State: *out.State, CodeVerifier: verifier}, nil
}

// CompleteOIDCLogin finishes a login from BeginOIDCLogin (POST
// /auth/oidc/external/token) and returns a new client token for the user. The
// server creates that client elevated for a short time. Each state works once.
// Sends no credential.
func (c *Client) CompleteOIDCLogin(ctx context.Context, p OIDCCompleteParams) (*OIDCLoginResult, error) {
	if err := checkVerifier(p.CodeVerifier); err != nil {
		return nil, err
	}
	if p.State == "" {
		return nil, errors.New("gotify: state is required")
	}
	code := p.Code
	if p.CallbackURL != "" {
		if code != "" {
			return nil, errors.New("gotify: set Code or CallbackURL, not both")
		}
		u, err := url.Parse(p.CallbackURL)
		if err != nil || u.Scheme == "" {
			return nil, errors.New("gotify: callback URL is not a URL")
		}
		q := u.Query()
		// Check state first, so a forged redirect can't pass for a provider answer.
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(p.State)) != 1 {
			return nil, &OIDCCallbackError{StateMismatch: true}
		}
		if q.Has("error") {
			return nil, &OIDCCallbackError{OAuthError: q.Get("error"), OAuthErrorDescription: q.Get("error_description")}
		}
		code = q.Get("code")
	}
	if code == "" {
		return nil, errors.New("gotify: code is required")
	}
	in := map[string]string{"code": code, "state": p.State, "code_verifier": p.CodeVerifier}
	var out OIDCLoginResult
	if err := c.do(ctx, "POST", oidcTokenPath, nil, in, &out, AuthNone); err != nil {
		return nil, err
	}
	if out.Token == "" {
		return nil, &Error{Status: 200, Method: "POST", Path: oidcTokenPath, Description: "no token in the answer"}
	}
	return &out, nil
}
