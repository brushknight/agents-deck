// Package archtest holds the test that keeps the backend's layers apart:
// domain, application, infrastructure and app, as docs/architecture.md
// describes them.
//
// It has no code of its own. Run it with `go test ./internal/archtest`.
// A package's layer is its folder (layers_test.go). The rules have no
// exceptions: there is no allowlist, and an import that breaks a rule fails
// the test.
package archtest
