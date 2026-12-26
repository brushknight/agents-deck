package clock

import (
	"fmt"
	"time"
)

// WarnSkew is how far apart two machines' wall clocks may be before the deck
// says so (log, agentctl doctor, GET /admin/v1/system). Under it, the HLC
// orders shared changes well enough; over it, a change made later on the
// machine whose clock is behind can lose to an earlier one. The brief's
// second step (over MaxAhead, the shared feed pauses for that machine)
// comes with the feed.
const WarnSkew = 30 * time.Second

// Skew estimates how far another machine's wall clock is ahead of this
// one's (negative: behind), from one request: sent and received are this
// machine's wall clock when it sent the request and when the answer came
// back; remote is the other machine's wall clock in the answer. The answer
// was made somewhere between sent and received, so the midpoint is taken
// (as NTP does): the estimate is off by at most half the round trip.
func Skew(sent, received, remote time.Time) time.Duration {
	mid := sent.Add(received.Sub(sent) / 2)
	return remote.Sub(mid)
}

// Skewed: a skew this large is worth a warning. Half the round trip is
// taken off first, so a slow link alone never raises one.
func Skewed(skew, rtt time.Duration) bool {
	return abs(skew)-rtt/2 > WarnSkew
}

// Words says a skew from the user's side: "2 minutes ahead of this
// machine's", "45 seconds behind this machine's".
func Words(skew time.Duration) string {
	way := "ahead of"
	if skew < 0 {
		way = "behind"
	}
	d := abs(skew)
	var n string
	switch {
	case d < 90*time.Second:
		n = plural(int(d.Round(time.Second)/time.Second), "second")
	case d < 90*time.Minute:
		n = plural(int(d.Round(time.Minute)/time.Minute), "minute")
	default:
		n = plural(int(d.Round(time.Hour)/time.Hour), "hour")
	}
	return n + " " + way + " this machine's"
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
