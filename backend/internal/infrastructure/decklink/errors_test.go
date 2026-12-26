package decklink

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// sentinels are every error apperrors declares, by name, and the two a
// call that gives up returns.
var sentinels = map[string]error{
	"ErrAgentNotFound": apperrors.ErrAgentNotFound, "ErrAgentHeld": apperrors.ErrAgentHeld,
	"ErrNoPrompts": apperrors.ErrNoPrompts, "ErrNoTypeAhead": apperrors.ErrNoTypeAhead,
	"ErrNoQueue": apperrors.ErrNoQueue, "ErrNoQueueHere": apperrors.ErrNoQueueHere,
	"ErrNoQueued": apperrors.ErrNoQueued, "ErrQueueFull": apperrors.ErrQueueFull,
	"ErrForbidden": apperrors.ErrForbidden, "ErrLocalOnly": apperrors.ErrLocalOnly,
	"ErrConflict": apperrors.ErrConflict, "ErrUnavailable": apperrors.ErrUnavailable,
	"ErrMissing": apperrors.ErrMissing, "ErrAgentBusy": apperrors.ErrAgentBusy,
	"ErrAgentAsking": apperrors.ErrAgentAsking, "ErrAgentStarting": apperrors.ErrAgentStarting,
	"ErrAgentExited": apperrors.ErrAgentExited, "ErrReadOnly": apperrors.ErrReadOnly,
	"ErrStalePrompt": apperrors.ErrStalePrompt, "ErrBadKey": apperrors.ErrBadKey,
	"ErrNoBootloader": apperrors.ErrNoBootloader, "ErrNotSelfUpdating": apperrors.ErrNotSelfUpdating,
	"ErrNoReleaseKey": apperrors.ErrNoReleaseKey, "ErrNoListener": apperrors.ErrNoListener,
	"ErrBadPairingCode": apperrors.ErrBadPairingCode, "ErrUnknownDevice": apperrors.ErrUnknownDevice,
	"ErrInvalid": apperrors.ErrInvalid, "ErrRefused": apperrors.ErrRefused,
	"ErrTypedPartly":    apperrors.ErrTypedPartly,
	"ErrPromptInFlight": apperrors.ErrPromptInFlight,
	"context.Canceled":  context.Canceled, "context.DeadlineExceeded": context.DeadlineExceeded,
}

// Deck Link's table answers every error as the web API's does: a board's
// Result and its audit line name the status of the route its command stands
// for, so the two never part.
func TestStatusesAreTheAPIOnes(t *testing.T) {
	check := func(name string, err error) {
		if got, want := statusOf(err), httpapi.StatusOf(err); got != want {
			t.Errorf("%s: Deck Link answers %d, the API %d", name, got, want)
		}
	}
	check("nil", nil)
	check("an error no row knows", errors.New("odd"))
	for name, err := range sentinels {
		check(name, err)
		check(name+", wrapped", fmt.Errorf("doing it: %w", err))
		for other, err2 := range sentinels {
			check(name+" and "+other, errors.Join(err, err2))
		}
	}
}

// sentinels names every error apperrors declares.
func TestSentinelsAreEveryAppError(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "application", "apperrors", "*.go"))
	fset := token.NewFileSet()
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(x ast.Node) bool {
			if v, ok := x.(*ast.ValueSpec); ok {
				for _, id := range v.Names {
					if strings.HasPrefix(id.Name, "Err") {
						n++
						if sentinels[id.Name] == nil {
							t.Errorf("apperrors.%s is not in sentinels: add it", id.Name)
						}
					}
				}
			}
			return true
		})
	}
	if n < 20 {
		t.Fatalf("found only %d errors in apperrors: is the test running from its folder?", n)
	}
}
