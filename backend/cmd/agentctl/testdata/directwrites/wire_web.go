// The service's own wiring: not scanned.
package main

import "os"

func serviceWrite() { _ = os.WriteFile("a", nil, 0o600) }
