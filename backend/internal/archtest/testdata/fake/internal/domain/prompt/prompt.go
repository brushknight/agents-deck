// A domain package that dot-imports "time", so it could read the clock unseen.
package prompt

import . "time"

const Tick = Second
