// A test file: not scanned.
package main

import "os"

func testWrite() { _ = os.WriteFile("a", nil, 0o600) }
