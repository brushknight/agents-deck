package tmux

import "time"

func Sessions() int { return time.Now().Second() } // infrastructure may read the clock
