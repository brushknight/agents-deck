// Package archtest holds the test that keeps the backend's layers apart:
// domain, application, infrastructure and app, as docs/architecture.md
// describes them.
//
// It has no code of its own. Run it with `go test ./internal/archtest`.
// The layer of every package is in layers_test.go; the imports that break the
// rules today, and may stay until the PR named beside them, are in
// allowlist.txt. That list only shrinks: the test fails on an entry that is
// no longer needed.
package archtest
