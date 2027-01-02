# gotify-sdk-go

[![Go Reference](https://pkg.go.dev/badge/github.com/happyx94/gotify-sdk-go.svg)](https://pkg.go.dev/github.com/happyx94/gotify-sdk-go)
[![CI](https://github.com/happyx94/gotify-sdk-go/actions/workflows/ci.yml/badge.svg)](https://github.com/happyx94/gotify-sdk-go/actions/workflows/ci.yml)

Go client for the [Gotify](https://gotify.net) server API, written for Gotify 3.

Maintained by [@happyx94](https://github.com/happyx94). Not affiliated with the Gotify project.

- Standard library only, including the WebSocket used for the message stream.
- Handles the Gotify 3 changes: tokens only on create or rotate, session elevation, relative paging links.
- Tested in CI against a real Gotify 3.2.0 server.
- Go 1.22+.

## Install

```sh
go get github.com/happyx94/gotify-sdk-go
```

## Send a message

```go
import gotify "github.com/happyx94/gotify-sdk-go"

g, err := gotify.New("https://push.example.com", gotify.Options{AppToken: os.Getenv("GOTIFY_APP_TOKEN")})
if err != nil {
	log.Fatal(err)
}
_, err = g.SendMessage(ctx, gotify.MessageParams{
	Title:    "Backup",
	Message:  "Nightly backup **finished** in 4m",
	Priority: gotify.Priority(5),
	Extras: gotify.Extras{
		gotify.ExtrasDisplay:      gotify.DisplayExtras{ContentType: "text/markdown"},
		gotify.ExtrasNotification: gotify.NotificationExtras{Click: &gotify.ClickAction{URL: "https://example.com/backups"}},
	},
})
```

## Stream new messages

```go
g, _ := gotify.New("https://push.example.com", gotify.Options{ClientToken: os.Getenv("GOTIFY_CLIENT_TOKEN")})

s, err := g.Stream(ctx, gotify.StreamOptions{})
if err != nil {
	log.Fatal(err)
}
for m := range s.Messages() {
	fmt.Println(m.AppID, m.Title, m.Message)
}
log.Println("stream stopped:", s.Err())
```

The stream reconnects with backoff (about 1s doubling to 30s, with jitter) and, after a reconnect,
fetches the messages that came in while it was down and delivers them oldest first, since Gotify
doesn't replay them. If more than 1000 came in, you get the newest 1000. To know where to start,
it asks for the newest message ID when it first connects.
Turn this off with `NoCatchUp`.

It stops for good when the context ends, on `Close`, or when the server rejects the credential (for
example, the client was deleted). `Err` then returns an error that matches `gotify.ErrUnauthorized`
(401) or `gotify.ErrForbidden` (403). With `MaxAttempts` set, it also stops after that many failed
retries in a row. A socket that opens but closes within 5s (or `MaxDelay`, if lower) counts as a
failed retry, so a proxy that accepts and drops the socket can't keep it reconnecting forever.

The credential goes in a header (`X-Gotify-Key`, or `Authorization` for Basic auth), never in the
URL, and `Options.Header` is sent too. So the stream works behind auth proxies like Cloudflare Access.

## Read messages

```go
// One page, newest first
page, err := g.Messages(ctx, gotify.ListMessagesOptions{Limit: 50})

// Every message, page by page
err = g.EachMessage(ctx, gotify.EachMessageOptions{AppID: 3}, func(m gotify.Message) bool {
	fmt.Println(m.ID, m.Message)
	return true // false stops
})
```

`EachMessage` pages with `paging.since`, not the `next` link. Gotify 3 made `next` a relative path,
which breaks clients that follow it as a URL; `since` works on Gotify 2 and 3 and under a subpath.

## Gotify 3 notes

**Tokens are only returned once.** `CreateApplication` and `CreateClient` return the token.
`Applications`, `Clients` and the update calls leave `Token` empty. To get a new app token, rotate it:

```go
token, err := admin.RotateApplicationToken(ctx, appID) // the old token stops working
```

**Some calls need an elevated session.** On Gotify 3, deleting apps and clients, rotating tokens,
changing your password and all user admin need elevation. Basic auth always counts as elevated. A
plain client token gets a 403 that matches `gotify.ErrElevationRequired`:

```go
err := g.DeleteApplication(ctx, id)
if errors.Is(err, gotify.ErrElevationRequired) {
	// elevate the client for 10 minutes, using Basic auth
	err = admin.ElevateClient(ctx, clientID, 10*time.Minute)
}
```

When a `Client` has both a client token and Basic auth, it uses Basic auth for the calls that need
elevation and the token for the rest.

**Getting a client token.** With only a user name and password:

```go
admin, _ := gotify.New(serverURL, gotify.Options{Username: "admin", Password: pass})
c, err := admin.CreateClient(ctx, gotify.ClientParams{Name: "my-tool"})
// keep c.Token; it isn't shown again
```

## Which credential each call uses

| Calls | Credential |
| --- | --- |
| `SendMessage` | app token, else client token or Basic auth (then `AppID` is required) |
| delete app or client, rotate token, elevate, change password, users | Basic auth, else client token (must be elevated) |
| `Logout` | client token only (`Options.ClientToken`) |
| everything else that needs auth, `Stream` | client token, else Basic auth |
| `Health`, `Version`, `Info`, public `CreateUser` sign-up, `BeginOIDCLogin`, `CompleteOIDCLogin` | none |

`Do` calls any path with the credential you pick, for endpoints this package doesn't wrap.

## Coverage

- Messages: send, list one page, walk all pages, delete one, per app, or all
- Applications: list, create, update, delete, rotate token, upload and delete image, image URL
- Clients: list, create, update (keeps the expiry when left out), delete, elevate, `Logout` (deletes the client behind the current token, no elevation needed)
- Users: current user, change password, list, get, create (or public sign-up), update, delete
- Plugins: list, enable, disable, config (YAML), display
- Server: health, version, `/gotifyinfo`
- OIDC login for apps (Gotify 3.2+): `BeginOIDCLogin`, `CompleteOIDCLogin`, with PKCE
- Stream: WebSocket with reconnect, catch-up, ping and idle timeout

Not covered: the web UI session cookie. Use a client token, Basic auth or the OIDC login below.

## OIDC login for apps

Gotify 3.2 added a single sign-on login for native, desktop and CLI apps when the server has OIDC on
(`Info` reports `OIDC: true`; otherwise `BeginOIDCLogin` returns an error matching `ErrNotFound`). It
returns a new client token for the user:

```go
// ctx and callbackURL come from your app; check each err
g, _ := gotify.New("https://push.example.com", gotify.Options{})
start, err := g.BeginOIDCLogin(ctx, gotify.OIDCLoginParams{
	Name:        "my-cli",
	RedirectURI: "http://127.0.0.1:8765/callback", // registered at the identity provider
})
// open start.AuthorizeURL in a browser, then read the redirect your app receives
res, err := g.CompleteOIDCLogin(ctx, gotify.OIDCCompleteParams{
	CallbackURL:  callbackURL, // or Code: the code query value
	State:        start.State,
	CodeVerifier: start.CodeVerifier,
})
me, _ := gotify.New("https://push.example.com", gotify.Options{ClientToken: res.Token})
```

The PKCE verifier (RFC 7636, S256) is made for you; pass `CodeVerifier` to use your own, and
`NewPKCE` and `PKCEChallenge` are exported. With `CallbackURL`, the redirect's state is checked
before anything else is read: a mismatch, or an error from the identity provider, returns an
`*OIDCCallbackError` and nothing is sent to Gotify. Each state works once. The server creates the
client elevated for a short time.

## Errors

Non-2xx answers return a `*gotify.Error` with the status, method, path and Gotify's error body. Match
them with `errors.Is` against `ErrUnauthorized`, `ErrForbidden`, `ErrElevationRequired` and
`ErrNotFound`.

## Safety

- Tokens go in headers only, never in URLs.
- Redirects that leave the server's origin are refused, so a token is never sent to another host.
- Responses are capped at 64 MiB and stream messages at 32 MiB.
- Redirects that would change the method (a POST turned into a GET) are refused.
- `New` rejects base URLs with a user name, query or fragment.

## Tests

`go test ./...` runs unit tests. To also run the live tests against a throwaway Gotify 3 server
(they create and delete apps, clients, users and messages):

```sh
GOTIFY_URL=http://127.0.0.1:8080 GOTIFY_ADMIN_PASS=... go test -run TestLive -v .
```

## License

MIT
