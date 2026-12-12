// A domain package that touches the file system.
package prompt

import "os"

var Home = os.Getenv
