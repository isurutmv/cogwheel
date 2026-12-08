// Package clock is the framework's source of the current time. It is
// time.Now, except that tests can freeze it or move it, so that expiry and
// timestamps can be tested without waiting:
//
//	clock.Freeze(time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC))
//	defer clock.Reset()
//	clock.Travel(2 * time.Hour) // reset links, sessions, cache entries... expire
//
// Code measuring how long something took keeps using time.Now and time.Since:
// only wall-clock decisions (expiry, timestamps, schedules) go through clock.
//
// The clock is global to the process, so tests that change it can't run in
// parallel with tests that depend on it.
package clock

import (
	"sync/atomic"
	"time"
)

var frozen atomic.Pointer[time.Time]

// Now returns the current time: time.Now, or the frozen time.
func Now() time.Time {
	if t := frozen.Load(); t != nil {
		return *t
	}
	return time.Now()
}

// Since returns the time elapsed since t, by Now.
func Since(t time.Time) time.Duration { return Now().Sub(t) }

// Until returns the duration until t, by Now.
func Until(t time.Time) time.Duration { return t.Sub(Now()) }

// Freeze stops the clock at t (or at the current time, without t) until Reset.
func Freeze(t ...time.Time) {
	at := Now()
	if len(t) > 0 {
		at = t[0]
	}
	frozen.Store(&at)
}

// Travel moves the clock by d (backwards when negative) and freezes it there.
func Travel(d time.Duration) { Freeze(Now().Add(d)) }

// Frozen reports whether the clock is frozen.
func Frozen() bool { return frozen.Load() != nil }

// Reset returns the clock to real time.
func Reset() { frozen.Store(nil) }
