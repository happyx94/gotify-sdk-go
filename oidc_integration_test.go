package gotify

// Runs the OIDC login for apps against a real Gotify 3.2 with OIDC on and a
// mock identity provider when GOTIFY_OIDC_URL is set. GOTIFY_PLAIN_URL (a
// Gotify with OIDC off) adds the 404 check. OIDC_EXPECT_USER defaults to
// oidc-user. Set GOTIFY_OIDC_REQUIRED=1 to fail instead of skip.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestOIDCLivePlain(t *testing.T) {
	plain := os.Getenv("GOTIFY_PLAIN_URL")
	if plain == "" {
		if os.Getenv("GOTIFY_OIDC_REQUIRED") != "" {
			t.Fatal("GOTIFY_PLAIN_URL must be set")
		}
		t.Skip("GOTIFY_PLAIN_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := must(New(plain, Options{}))
	if _, err := c.BeginOIDCLogin(ctx, OIDCLoginParams{Name: "sdk-it", RedirectURI: "http://127.0.0.1:9/cb"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestOIDCLiveLogin(t *testing.T) {
	base := os.Getenv("GOTIFY_OIDC_URL")
	if base == "" {
		if os.Getenv("GOTIFY_OIDC_REQUIRED") != "" {
			t.Fatal("GOTIFY_OIDC_URL must be set")
		}
		t.Skip("GOTIFY_OIDC_URL not set")
	}
	user := os.Getenv("OIDC_EXPECT_USER")
	if user == "" {
		user = "oidc-user"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	anon := must(New(base, Options{}))
	info, err := anon.Info(ctx)
	check(t, err)
	if !info.OIDC {
		t.Fatal("server reports OIDC off")
	}
	const redirect = "http://127.0.0.1:9/cb"
	start, err := anon.BeginOIDCLogin(ctx, OIDCLoginParams{Name: "sdk-oidc-it", RedirectURI: redirect})
	check(t, err)
	au, err := url.Parse(start.AuthorizeURL)
	check(t, err)
	if au.Query().Get("code_challenge_method") != "S256" || au.Query().Get("redirect_uri") != redirect {
		t.Fatalf("authorize URL %s", start.AuthorizeURL)
	}

	// Gotify asks for prompt=login, so the mock provider shows its login form; submit it like a user.
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := hc.Get(start.AuthorizeURL)
	check(t, err)
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode == 200 {
		form := url.Values{
			"username": {user},
			"claims":   {`{"sub":"` + user + `","preferred_username":"` + user + `","aud":["gotify"]}`},
		}
		res, err = hc.PostForm(start.AuthorizeURL, form)
		check(t, err)
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}
	if res.StatusCode < 300 || res.StatusCode >= 400 {
		t.Fatalf("provider answered %d", res.StatusCode)
	}
	callback := res.Header.Get("Location")
	if !strings.HasPrefix(callback, redirect+"?") {
		t.Fatalf("callback %q", callback)
	}

	out, err := anon.CompleteOIDCLogin(ctx, OIDCCompleteParams{CallbackURL: callback, State: start.State, CodeVerifier: start.CodeVerifier})
	check(t, err)
	if out.User.Name != user {
		t.Errorf("user %q", out.User.Name)
	}

	me := must(New(base, Options{ClientToken: out.Token}))
	cur, err := me.CurrentUser(ctx)
	check(t, err)
	if cur.Name != user || cur.ClientID < 1 {
		t.Errorf("current user %+v", cur)
	}
	if cur.ElevatedUntil == nil {
		t.Error("a client from OIDC login starts elevated")
	}
	clients, err := me.Clients(ctx)
	check(t, err)
	found := false
	for _, cl := range clients {
		if cl.ID == cur.ClientID && cl.Name == "sdk-oidc-it" {
			found = true
		}
	}
	if !found {
		t.Error("the new client is not listed under its name")
	}

	// A used callback can't be exchanged again, and Gotify says so (not a network error).
	_, err = anon.CompleteOIDCLogin(ctx, OIDCCompleteParams{CallbackURL: callback, State: start.State, CodeVerifier: start.CodeVerifier})
	var ge *Error
	if !errors.As(err, &ge) || ge.Status < 400 {
		t.Errorf("a used callback: want a Gotify error, got %v", err)
	}
	check(t, me.Logout(ctx))
}
