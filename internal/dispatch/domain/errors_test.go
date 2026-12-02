package domain

import (
	"errors"
	"testing"
)

func TestViolations(t *testing.T) {
	if err := Violations(nil); err != nil {
		t.Fatalf("Violations(nil) = %#v, want nil", err)
	}
	err := Violations([]Conflict{{ErrDriverRest, "V2"}, {ErrVehicleOverlap, "V3"}})
	var es Errors
	if !errors.As(err, &es) || len(es) != 2 {
		t.Fatalf("Violations = %#v, want Errors com 2 itens", err)
	}
	want := []Error{
		{Rule: ErrDriverRest, Message: "driver would not have the minimum rest relative to trip V2", ConflictingTrip: "V2"},
		{Rule: ErrVehicleOverlap, Message: "vehicle is already allocated to overlapping trip V3", ConflictingTrip: "V3"},
	}
	for i := range want {
		if *es[i] != want[i] {
			t.Errorf("violations[%d] = %+v, want %+v", i, *es[i], want[i])
		}
	}
	// A primeira violação é a que errors.Is e Error() enxergam.
	if !errors.Is(err, ErrDriverRest) || errors.Is(err, ErrVehicleOverlap) || err.Error() != want[0].Message {
		t.Errorf("o erro deveria se comportar como a primeira violação; Error() = %q", err.Error())
	}
}

func TestResourceErrors(t *testing.T) {
	driver := UnknownResource(Driver, "99999")
	vehicle := GarageMismatch(Vehicle, "50601", "GAR02", "GAR01")

	if err := ResourceErrors(nil, nil); err != nil {
		t.Fatalf("ResourceErrors(nil, nil) = %#v, want nil", err)
	}
	tests := []struct {
		name            string
		driver, vehicle *Error
		want            []*Error
	}{
		{"só o motorista", driver, nil, []*Error{driver}},
		{"só o veículo", nil, vehicle, []*Error{vehicle}},
		{"os dois, motorista primeiro", driver, vehicle, []*Error{driver, vehicle}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var es Errors
			if !errors.As(ResourceErrors(tt.driver, tt.vehicle), &es) || len(es) != len(tt.want) {
				t.Fatalf("ResourceErrors = %v, want %d itens", es, len(tt.want))
			}
			for i := range tt.want {
				if es[i] != tt.want[i] {
					t.Errorf("errors[%d] = %+v, want %+v", i, *es[i], *tt.want[i])
				}
			}
		})
	}
	if driver.Field != "driver_registration" || vehicle.Field != "vehicle_prefix" {
		t.Errorf("Field = %q, %q", driver.Field, vehicle.Field)
	}
}

// O conflito da rede de segurança não sabe a viagem.
func TestConstraintConflictWithoutTrip(t *testing.T) {
	var e *Error
	if !errors.As(ConstraintConflict(Vehicle), &e) || e.ConflictingTrip != "" || e.Rule != ErrVehicleOverlap {
		t.Errorf("ConstraintConflict(Vehicle) = %+v", e)
	}
}
