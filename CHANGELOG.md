# Changelog

## 0.3.0

- OIDC login for apps (Gotify 3.2+): `BeginOIDCLogin` starts it and returns the provider URL to open,
  `CompleteOIDCLogin` exchanges the code (or the whole redirect URL) for a new client token. PKCE
  (RFC 7636, S256) is made for you; `NewPKCE` and `PKCEChallenge` are exported. A redirect whose
  state doesn't match is refused before its error or code is read, and a provider error returns
  `*OIDCCallbackError`. Same behavior as gotify-sdk 0.3.0 for TypeScript.
- A new CI job, non-blocking for now, runs the full login against a real Gotify 3.2.0 and a mock
  identity provider.

## 0.2.1

- The `MaxAttempts` give-up error read `giving up: %!w(<nil>)` when the last socket closed cleanly.
  It now reads `stream could not stay connected after N retries; giving up`, the same as the
  TypeScript client, and only wraps a cause when there is one. Code that matched the old
  `failed to connect` text needs updating.
- A socket's time connected is now counted from the handshake, not from the dial, so a slow
  handshake followed by an instant drop still counts as a failed retry.
- The 5s bar for resetting the retry count is capped at `MaxDelay`, matching the TypeScript client.
  Before, with `MaxDelay` under 5s, sockets that stayed up longer than the backoff still used up
  `MaxAttempts`.

## 0.2.0

- Added `Logout` to delete the Gotify client associated with the current client token. Thanks @Phoenix0531-sudo (#4).
- Tests for the plugin calls: enable, disable, YAML config in and out, display. Thanks @HohoHocCode (#3).

## 0.1.0

First release. Written against Gotify 3.2.0.

- `Client` with app token, client token and Basic auth, sent in the `X-Gotify-Key` or
  `Authorization` header. Basic auth is used for calls that need elevation when both are set.
- Messages, applications (including token rotation and images), clients (including elevation),
  users, plugins, health, version and `/gotifyinfo`.
- `EachMessage` pages with `paging.since`, so Gotify 3's relative `next` links are not a problem.
- `Stream`: standard library WebSocket with reconnect and backoff, catch-up of missed messages,
  pings, an idle timeout, and the credential in a header.
- Errors match `ErrUnauthorized`, `ErrForbidden`, `ErrElevationRequired` and `ErrNotFound`.
- Redirects to another origin, or that change the method, are refused.
