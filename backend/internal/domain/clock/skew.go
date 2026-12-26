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

// ClearSkew is where a warning raised over WarnSkew goes again. The gap
// between them keeps a skew near 30 seconds, measured a little differently
// on each heartbeat, from turning the warning on and off every 10 seconds.
const ClearSkew = 20 * time.Second

// Skewed says whether a skew is worth a warning, given whether it was at
// the last measure (was): over WarnSkew it starts, under ClearSkew it ends,
// in between it stays as it was. Half the round trip is taken off first, so
// a slow link alone never raises one.
func Skewed(skew, rtt time.Duration, was bool) bool {
	d := abs(skew) - rtt/2
	if was {
		return d > ClearSkew
	}
	return d > WarnSkew
}

// Words says a skew from the user's side: "2 minutes ahead of this
// machine's", "45 seconds behind this machine's".
func Words(skew time.Duration) string {
	way := "ahead of"
	if skew < 0 {
		way = "behind"
	}
	return Span(skew) + " " + way + " this machine's"
}

// Span says a length of time, rounded, without its sign: "45 seconds",
// "2 minutes", "26 hours".
func Span(d time.Duration) string {
	d = abs(d)
	switch {
	case d < 90*time.Second:
		return plural(int(d.Round(time.Second)/time.Second), "second")
	case d < 90*time.Minute:
		return plural(int(d.Round(time.Minute)/time.Minute), "minute")
	default:
		return plural(int(d.Round(time.Hour)/time.Hour), "hour")
	}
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
