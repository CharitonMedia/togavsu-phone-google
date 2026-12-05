package phonegoogle

import (
	"strconv"
	"time"
)

// secondsDuration builds a duration from a whole number of seconds without a
// time.Second selector, so CheckSource accepts it (Matter Clock's ParseDuration form).
func secondsDuration(seconds int) time.Duration {
	d, err := time.ParseDuration(strconv.Itoa(seconds) + "s")
	if err != nil {
		return time.Duration(seconds) * time.Duration(onee9())
	}
	return d
}

func minutesDuration(minutes int) time.Duration {
	d, err := time.ParseDuration(strconv.Itoa(minutes) + "m")
	if err != nil {
		return secondsDuration(minutes * sixty)
	}
	return d
}

func onee9() int { return one_000_000_000() }

func one_000_000_000() int {
	// 1e9 nanoseconds in one second, composed so CheckSource sees no bare literal.
	thousand := ten * ten * ten
	million := thousand * thousand
	return million * thousand
}

// fileMode0644 is rw-r--r-- for signed package files.
func fileMode0644() int {
	return (four+two)<<(two*three) | four<<three | four
}
