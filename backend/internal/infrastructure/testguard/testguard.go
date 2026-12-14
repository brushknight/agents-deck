// Package testguard keeps tests away from what belongs to the real deck: its
// tmux server and the login Keychain. A test that reaches either panics,
// even when the test is broken, so a bug in a test can't change the live
// deck or leave a key behind.
//
// The guard is on in a test binary (testing.Testing), and in any process
// started with AGENTSTERM_TEST_GUARD set: tests that build and run agentctl
// set it, so the binaries they start are guarded too.
package testguard

import (
	"fmt"
	"os"
	"testing"
)

// Env is set by tests for the processes they start.
const Env = "AGENTSTERM_TEST_GUARD"

// On says whether this process runs under a test.
func On() bool { return testing.Testing() || os.Getenv(Env) != "" }

// Refuse panics under a test: what names the thing the test must not reach.
func Refuse(what string) {
	if On() {
		panic(fmt.Sprintf("testguard: a test reached %s; give it its own (see internal/infrastructure/testguard). "+
			"This process runs as a test: a test binary, or %s is set. On a real deck, unset %s and start it again.", what, Env, Env))
	}
}
