package clock

import (
	"testing"
	"time"
)

func TestSystemNowIsUTC(t *testing.T) {
	var c Clock = System{}
	if loc := c.Now().Location(); loc != time.UTC {
		t.Fatalf("want UTC, got %v", loc)
	}
}

func TestFixedAlwaysReturnsSameInstant(t *testing.T) {
	at := time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC)
	var c Clock = Fixed(at)
	for range 3 {
		if got := c.Now(); !got.Equal(at) {
			t.Fatalf("got %v, want %v", got, at)
		}
	}
}
