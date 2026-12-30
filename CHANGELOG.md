# Changelog

## Unreleased

- Added `Logout` to delete the Gotify client associated with the current client token.
- Tests for the plugin calls: enable, disable, YAML config in and out, display.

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
