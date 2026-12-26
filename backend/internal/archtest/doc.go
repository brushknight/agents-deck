// Package archtest holds the test that keeps the backend's layers apart:
// domain, application, infrastructure and app, as docs/architecture.md
// describes them.
//
// Run it with `go test ./internal/archtest`. A package's layer is its folder
// (layers.go). The rules have no exceptions: there is no allowlist, and an
// import that breaks a rule fails the test.
//
// Its only code outside the tests is what the test and cmd/archdiagram
// share: the layer table, the loader and the rules (load.go), and the
// diagram drawn from them (diagram.go), checked in as
// docs/architecture/layers.md.
package archtest
