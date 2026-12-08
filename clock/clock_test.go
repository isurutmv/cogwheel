package clock_test

import (
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/clock"
)

func TestClock(t *testing.T) {
	t.Cleanup(clock.Reset)
	if clock.Frozen() || time.Since(clock.Now()) > time.Second {
		t.Fatal("the clock should start at real time")
	}

	at := time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC)
	clock.Freeze(at)
	if !clock.Now().Equal(at) || !clock.Frozen() {
		t.Fatalf("frozen at %v, want %v", clock.Now(), at)
	}
	time.Sleep(2 * time.Millisecond)
	if !clock.Now().Equal(at) {
		t.Fatal("a frozen clock shouldn't move")
	}

	clock.Travel(90 * time.Minute)
	if want := at.Add(90 * time.Minute); !clock.Now().Equal(want) {
		t.Fatalf("after travelling: %v, want %v", clock.Now(), want)
	}
	if clock.Since(at) != 90*time.Minute || clock.Until(at.Add(2*time.Hour)) != 30*time.Minute {
		t.Fatal("Since and Until should use the frozen time")
	}
	clock.Travel(-2 * time.Hour)
	if want := at.Add(-30 * time.Minute); !clock.Now().Equal(want) {
		t.Fatalf("travelling back: %v, want %v", clock.Now(), want)
	}

	clock.Reset()
	if clock.Frozen() || time.Since(clock.Now()) > time.Second {
		t.Fatal("Reset should return to real time")
	}
	clock.Freeze()
	if time.Since(clock.Now()) > time.Second {
		t.Fatal("Freeze without a time freezes now")
	}
}
