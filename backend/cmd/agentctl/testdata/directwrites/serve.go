// serve, which hands the flags to the app: not scanned.
package main

import "os"

func serviceWrite() { _ = os.WriteFile("a", nil, 0o600) }
