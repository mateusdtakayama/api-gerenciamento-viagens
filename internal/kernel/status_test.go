package kernel

import "testing"

func TestParseTripStatus(t *testing.T) {
	cases := []struct {
		in     string
		want   TripStatus
		wantOK bool
	}{
		{"scheduled", StatusScheduled, true},
		{"cancelled", StatusCancelled, true},
		{"", "", false},
		{"done", "", false},
		{"Scheduled", "", false},
		{"canceled", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseTripStatus(tc.in)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("ParseTripStatus(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestSituation(t *testing.T) {
	cases := []struct {
		status    TripStatus
		allocated bool
		want      Situation
	}{
		{StatusScheduled, true, SituationAllocated},
		{StatusScheduled, false, SituationPending},
		// C tem precedência: uma cancelada nunca sai como A.
		{StatusCancelled, true, SituationCancelled},
		{StatusCancelled, false, SituationCancelled},
	}
	for _, tc := range cases {
		if got := tc.status.Situation(tc.allocated); got != tc.want {
			t.Errorf("%s.Situation(%v) = %c, want %c", tc.status, tc.allocated, got, tc.want)
		}
	}
}
