# Contributing

Bug reports and PRs are welcome. Small focused PRs are easiest to review.

## Before you start

- For a new endpoint or a behavior change, open an issue first so we can agree on the shape.
- Issues labeled `good first issue` are small and have the relevant code and docs linked.
- Please link the Gotify source or its [API spec](https://github.com/gotify/server/blob/master/docs/spec.json)
  for any endpoint or field you add or change. The client is written for Gotify 3.

## Running the checks

Go 1.22 is the oldest supported version. The package uses only the standard library; please keep
it that way. CI runs these on every push:

```sh
gofmt -l .
go vet ./...
go test -race -count=1 ./...
```

Unit tests run against `httptest` servers (see `newTest` in `client_test.go`), so they need no
Gotify. Add a test for every method or option you touch. CI also runs the `TestLive` tests in
`integration_test.go` against a real Gotify 3.2.0 server in Docker.

## Other ports

The same client exists for [TypeScript](https://github.com/happyx94/gotify-sdk). You don't need to
port your change. If it changes behavior, say so in the PR and I'll carry it over so both stay in
step.

## Releases

Add a line for your change at the top of `CHANGELOG.md` under an `Unreleased` heading. Releases
are tagged from `main`.

## Security

Please report security problems privately, as described in [SECURITY.md](SECURITY.md).
