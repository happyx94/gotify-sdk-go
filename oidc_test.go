package gotify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// RFC 7636 appendix B.
const (
	rfcVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	rfcChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

func TestPKCEChallengeRFC7636(t *testing.T) {
	got, err := PKCEChallenge(rfcVerifier)
	if err != nil {
		t.Fatal(err)
	}
	if got != rfcChallenge {
		t.Errorf("PKCEChallenge = %q, want %q", got, rfcChallenge)
	}
}

func TestNewPKCE(t *testing.T) {
	a, err := NewPKCE()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewPKCE()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(a.CodeVerifier) {
		t.Errorf("verifier %q", a.CodeVerifier)
	}
	if c, _ := PKCEChallenge(a.CodeVerifier); c != a.CodeChallenge {
		t.Errorf("challenge %q is not S256 of the verifier (%q)", a.CodeChallenge, c)
	}
	if a.CodeVerifier == b.CodeVerifier {
		t.Error("two verifiers are the same")
	}
}

func TestPKCEChallengeRefusesBadVerifiers(t *testing.T) {
	for _, v := range []string{"short", strings.Repeat("a", 129), strings.Repeat("a", 42) + "+", strings.Repeat("a", 42) + "é"} {
		if _, err := PKCEChallenge(v); err == nil {
			t.Errorf("PKCEChallenge(%q) should fail", v)
		}
	}
	if _, err := PKCEChallenge(strings.Repeat("a", 128)); err != nil {
		t.Error(err)
	}
	if _, err := PKCEChallenge(strings.Repeat("-._~", 11)); err != nil {
		t.Error(err)
	}
}

type oidcCall struct {
	path   string
	header http.Header
	body   map[string]string
}

func oidcServer(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) (*Client, func() []oidcCall) {
	t.Helper()
	var mu sync.Mutex
	calls := []oidcCall{}
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]string
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		calls = append(calls, oidcCall{path: r.URL.Path, header: r.Header.Clone(), body: body})
		mu.Unlock()
		if r.Method != "POST" {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		answer(w, r)
	}, Options{ClientToken: "Cc", Username: "u", Password: "p"})
	return c, func() []oidcCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]oidcCall(nil), calls...)
	}
}

func TestBeginOIDCLogin(t *testing.T) {
	c, calls := oidcServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/oidc/external/authorize" {
			writeJSON(w, 404, ErrorBody{Error: "Not Found", ErrorCode: 404})
			return
		}
		writeJSON(w, 200, map[string]string{"authorize_url": "https://idp.example.com/authorize?x=1", "state": "cli:abc"})
	})
	ctx := context.Background()
	r, err := c.BeginOIDCLogin(ctx, OIDCLoginParams{Name: "my-cli", RedirectURI: "http://127.0.0.1:8765/cb"})
	if err != nil {
		t.Fatal(err)
	}
	if r.AuthorizeURL != "https://idp.example.com/authorize?x=1" || r.State != "cli:abc" {
		t.Errorf("got %+v", r)
	}
	got := calls()[0]
	if len(got.body) != 3 || got.body["name"] != "my-cli" || got.body["redirect_uri"] != "http://127.0.0.1:8765/cb" {
		t.Errorf("body %v", got.body)
	}
	if want, _ := PKCEChallenge(r.CodeVerifier); got.body["code_challenge"] != want {
		t.Errorf("code_challenge %q, want %q", got.body["code_challenge"], want)
	}
	if got.header.Get("X-Gotify-Key") != "" || got.header.Get("Authorization") != "" {
		t.Error("the login must not send a credential")
	}

	// Your own verifier.
	r, err = c.BeginOIDCLogin(ctx, OIDCLoginParams{Name: "n", RedirectURI: "app://cb", CodeVerifier: rfcVerifier})
	if err != nil {
		t.Fatal(err)
	}
	if r.CodeVerifier != rfcVerifier || calls()[1].body["code_challenge"] != rfcChallenge {
		t.Errorf("own verifier: %+v %v", r, calls()[1].body)
	}
}

func TestBeginOIDCLoginChecksInputFirst(t *testing.T) {
	c, calls := oidcServer(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{}) })
	ctx := context.Background()
	for _, p := range []OIDCLoginParams{
		{RedirectURI: "app://cb"},
		{Name: "n"},
		{Name: "n", RedirectURI: "app://cb", CodeVerifier: "bad"},
		{Name: "n", RedirectURI: "no-scheme/cb"},
	} {
		if _, err := c.BeginOIDCLogin(ctx, p); err == nil {
			t.Errorf("%+v should fail", p)
		}
	}
	if len(calls()) != 0 {
		t.Errorf("%d requests sent", len(calls()))
	}
}

func TestBeginOIDCLoginErrors(t *testing.T) {
	ctx := context.Background()
	off, _ := oidcServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, ErrorBody{Error: "Not Found", ErrorCode: 404, ErrorDescription: "page not found"})
	})
	if _, err := off.BeginOIDCLogin(ctx, OIDCLoginParams{Name: "n", RedirectURI: "app://cb"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("OIDC off: %v", err)
	}
	half, _ := oidcServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"authorize_url": "https://idp/a"})
	})
	_, err := half.BeginOIDCLogin(ctx, OIDCLoginParams{Name: "n", RedirectURI: "app://cb"})
	var ge *Error
	if !errors.As(err, &ge) || ge.Status != 200 {
		t.Errorf("no state: %v", err)
	}
	for _, au := range []string{"", "javascript:alert(1)", "file:///etc/passwd", "/relative"} {
		srv, _ := oidcServer(t, func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, 200, map[string]string{"authorize_url": au, "state": "s"})
		})
		if _, err := srv.BeginOIDCLogin(ctx, OIDCLoginParams{Name: "n", RedirectURI: "app://cb"}); !errors.As(err, &ge) || ge.Status != 200 {
			t.Errorf("authorize_url %q: %v", au, err)
		}
	}
}

func TestCompleteOIDCLogin(t *testing.T) {
	c, calls := oidcServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/oidc/external/token" {
			writeJSON(w, 404, ErrorBody{Error: "Not Found", ErrorCode: 404})
			return
		}
		writeJSON(w, 200, map[string]any{"token": "CnewToken", "user": map[string]any{"id": 2, "name": "alice", "admin": false}})
	})
	ctx := context.Background()
	r, err := c.CompleteOIDCLogin(ctx, OIDCCompleteParams{Code: "abc", State: "s1", CodeVerifier: rfcVerifier})
	if err != nil {
		t.Fatal(err)
	}
	if r.Token != "CnewToken" || r.User.ID != 2 || r.User.Name != "alice" {
		t.Errorf("got %+v", r)
	}
	got := calls()[0]
	if len(got.body) != 3 || got.body["code"] != "abc" || got.body["state"] != "s1" || got.body["code_verifier"] != rfcVerifier {
		t.Errorf("body %v", got.body)
	}
	if got.header.Get("X-Gotify-Key") != "" || got.header.Get("Authorization") != "" {
		t.Error("the exchange must not send a credential")
	}

	// From a callback URL, with an escaped state.
	if _, err := c.CompleteOIDCLogin(ctx, OIDCCompleteParams{CallbackURL: "app://cb?code=xyz&state=s%3A1", State: "s:1", CodeVerifier: rfcVerifier}); err != nil {
		t.Fatal(err)
	}
	if calls()[1].body["code"] != "xyz" {
		t.Errorf("code from callback: %v", calls()[1].body)
	}
}

func TestCompleteOIDCLoginCallbackChecks(t *testing.T) {
	c, calls := oidcServer(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"token": "T"}) })
	ctx := context.Background()
	var ce *OIDCCallbackError

	_, err := c.CompleteOIDCLogin(ctx, OIDCCompleteParams{CallbackURL: "app://cb?code=xyz&state=other", State: "s", CodeVerifier: rfcVerifier})
	if !errors.As(err, &ce) || !ce.StateMismatch || !strings.Contains(err.Error(), "state does not match") {
		t.Errorf("state mismatch: %v", err)
	}

	_, err = c.CompleteOIDCLogin(ctx, OIDCCompleteParams{CallbackURL: "app://cb?error=access_denied&error_description=nope&state=s", State: "s", CodeVerifier: rfcVerifier})
	if !errors.As(err, &ce) || ce.StateMismatch || ce.OAuthError != "access_denied" || ce.OAuthErrorDescription != "nope" {
		t.Errorf("provider error: %v", err)
	}

	// A forged error redirect with the wrong state is a state mismatch, not a provider answer.
	_, err = c.CompleteOIDCLogin(ctx, OIDCCompleteParams{CallbackURL: "app://cb?error=access_denied&state=forged", State: "s", CodeVerifier: rfcVerifier})
	if !errors.As(err, &ce) || !ce.StateMismatch || ce.OAuthError != "" {
		t.Errorf("forged error: %v", err)
	}

	// No state in the callback at all.
	_, err = c.CompleteOIDCLogin(ctx, OIDCCompleteParams{CallbackURL: "app://cb?code=xyz", State: "s", CodeVerifier: rfcVerifier})
	if !errors.As(err, &ce) || !ce.StateMismatch {
		t.Errorf("missing state: %v", err)
	}

	for _, p := range []OIDCCompleteParams{
		{CallbackURL: "app://cb?state=s", State: "s", CodeVerifier: rfcVerifier},
		{CallbackURL: "not a url", State: "s", CodeVerifier: rfcVerifier},
		{CallbackURL: "app://cb?code=a&state=s", Code: "a", State: "s", CodeVerifier: rfcVerifier},
		{Code: "a", CodeVerifier: rfcVerifier},
		{Code: "a", State: "s", CodeVerifier: "x"},
		{State: "s", CodeVerifier: rfcVerifier},
	} {
		if _, err := c.CompleteOIDCLogin(ctx, p); err == nil || errors.As(err, &ce) {
			t.Errorf("%+v: want a plain input error, got %v", p, err)
		}
	}
	if len(calls()) != 0 {
		t.Errorf("%d requests sent", len(calls()))
	}
}

func TestCompleteOIDCLoginServerAnswers(t *testing.T) {
	ctx := context.Background()
	bad, _ := oidcServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 401, ErrorBody{Error: "Unauthorized", ErrorCode: 401, ErrorDescription: "token exchange failed"})
	})
	if _, err := bad.CompleteOIDCLogin(ctx, OIDCCompleteParams{Code: "a", State: "s", CodeVerifier: rfcVerifier}); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("401: %v", err)
	}
	empty, _ := oidcServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"user": map[string]any{"id": 1, "name": "a"}})
	})
	_, err := empty.CompleteOIDCLogin(ctx, OIDCCompleteParams{Code: "a", State: "s", CodeVerifier: rfcVerifier})
	var ge *Error
	if !errors.As(err, &ge) || ge.Status != 200 {
		t.Errorf("no token: %v", err)
	}
}
