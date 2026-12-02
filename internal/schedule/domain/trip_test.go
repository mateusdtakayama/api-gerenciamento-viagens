package domain

import "testing"

// A situação A/P/C da escala; C tem precedência sobre a alocação.
func TestSituation(t *testing.T) {
	alloc := &Allocation{DriverRegistration: "1", VehiclePrefix: "X"}
	tests := []struct {
		name string
		trip Trip
		want byte
	}{
		{"scheduled alocada", Trip{Status: "scheduled", Allocation: alloc}, 'A'},
		{"scheduled sem alocação", Trip{Status: "scheduled"}, 'P'},
		{"cancelled sem alocação", Trip{Status: "cancelled"}, 'C'},
		{"cancelled com alocação", Trip{Status: "cancelled", Allocation: alloc}, 'C'},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := byte(tt.trip.Situation()); got != tt.want {
				t.Errorf("situation = %q, quer %q", got, tt.want)
			}
		})
	}
}
