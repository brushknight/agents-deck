// An adapter that replaces a file itself, through an aliased "os", as a value.
package tmux

import files "os"

var mv = files.Rename
