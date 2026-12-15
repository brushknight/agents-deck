// Named like the wiring, but not one of its files: scanned.
package main

import "os"

func notWiring() { _ = os.WriteFile("a", nil, 0o600) }
