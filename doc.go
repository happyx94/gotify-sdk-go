// Package gotify is a client for the Gotify server API, written for Gotify 3.
//
// It has no dependencies outside the standard library, including the WebSocket
// used by [Client.Stream].
//
// Gotify 3 changed a few things that older clients get wrong:
//
//   - Tokens are only returned when an application or client is created, or when
//     an application token is rotated. List and update calls leave Token empty.
//   - Deleting applications and clients, rotating tokens, changing a password and
//     managing users need an elevated session. Basic auth always counts as
//     elevated, so the client uses it for those calls when it has both. A plain
//     client token gets an error that matches [ErrElevationRequired].
//   - paging.next is a relative path. [Client.EachMessage] pages with
//     paging.since instead, so it works on Gotify 2 and 3 and behind a proxy
//     that serves Gotify under a subpath.
//
// On Gotify 3.2+ with OIDC on, apps can sign users in through the identity
// provider: see [Client.BeginOIDCLogin] and [Client.CompleteOIDCLogin].
//
// Tokens are sent in the X-Gotify-Key header and Basic auth in Authorization,
// including on the stream, never in URLs. Credentials are never sent to
// another host: the client refuses redirects that leave the server's origin.
package gotify
