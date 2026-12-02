package dispatch

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"mplan/internal/dispatch/domain"
	"mplan/internal/platform/httpx"
)

// Cada erro de domínio sai com o status, o code e a mensagem do contrato
// (docs/openapi.yaml).
func TestErrorTable(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{"viagem inexistente", domain.TripNotFound("V9"), http.StatusNotFound, "trip_not_found", "trip V9 not found"},
		{"viagem cancelada", domain.TripCancelled("V1"), http.StatusConflict, "trip_cancelled", "trip V1 is cancelled"},
		{"campo inválido", domain.InvalidField("vehicle_prefix", "must not be empty"), http.StatusUnprocessableEntity, "invalid_field", "vehicle_prefix must not be empty"},
		{"motorista inexistente", domain.UnknownResource(domain.Driver, "99999"), http.StatusUnprocessableEntity, "unknown_driver", "driver 99999 not found"},
		{"veículo inexistente", domain.UnknownResource(domain.Vehicle, "ZZZ"), http.StatusUnprocessableEntity, "unknown_vehicle", "vehicle ZZZ not found"},
		{"motorista de outra garagem", domain.GarageMismatch(domain.Driver, "34567", "GAR02", "GAR01"), http.StatusUnprocessableEntity, "driver_garage_mismatch", "driver 34567 belongs to garage GAR02, trip belongs to GAR01"},
		{"veículo de outra garagem", domain.GarageMismatch(domain.Vehicle, "50601", "GAR02", "GAR01"), http.StatusUnprocessableEntity, "vehicle_garage_mismatch", "vehicle 50601 belongs to garage GAR02, trip belongs to GAR01"},
		{"motorista sobreposto", domain.Conflict{Rule: domain.ErrDriverOverlap, With: "V2"}.Err(), http.StatusConflict, "driver_overlap", "driver is already allocated to overlapping trip V2"},
		{"descanso do motorista", domain.Conflict{Rule: domain.ErrDriverRest, With: "V2"}.Err(), http.StatusConflict, "driver_rest_violation", "driver would not have the minimum rest relative to trip V2"},
		{"veículo sobreposto", domain.Conflict{Rule: domain.ErrVehicleOverlap, With: "V2"}.Err(), http.StatusConflict, "vehicle_overlap", "vehicle is already allocated to overlapping trip V2"},
		{"23P01 do motorista", domain.ConstraintConflict(domain.Driver), http.StatusConflict, "driver_overlap", "driver is already allocated to an overlapping trip"},
		{"23P01 do veículo", domain.ConstraintConflict(domain.Vehicle), http.StatusConflict, "vehicle_overlap", "vehicle is already allocated to an overlapping trip"},
		{"embrulhado", fmt.Errorf("allocate: %w", domain.TripCancelled("V1")), http.StatusConflict, "trip_cancelled", "trip V1 is cancelled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var he *httpx.Error
			if !errors.As(toHTTP(tt.err), &he) {
				t.Fatalf("toHTTP(%v) não é *httpx.Error", tt.err)
			}
			if he.Status != tt.wantStatus || he.Code != tt.wantCode || he.Message != tt.wantMsg {
				t.Errorf("toHTTP = %d %s %q, want %d %s %q", he.Status, he.Code, he.Message, tt.wantStatus, tt.wantCode, tt.wantMsg)
			}
		})
	}
}

// Um erro que não é de domínio segue igual e vira 500 em httpx.WriteError.
func TestErrorTable_UnknownErrorPassesThrough(t *testing.T) {
	other := errors.New("db down")
	if got := toHTTP(other); got != other {
		t.Errorf("toHTTP(%v) = %v, want o mesmo erro", other, got)
	}
	unmapped := &domain.Error{Rule: errors.New("regra sem linha"), Message: "x"}
	if got := toHTTP(unmapped); got != error(unmapped) {
		t.Errorf("erro de domínio sem linha na tabela = %v, want o mesmo erro", got)
	}
}

// Os erros do corpo saem em errors (com o campo); os conflitos, em violations
// (com a viagem). error é sempre o primeiro item.
func TestErrorTable_Lists(t *testing.T) {
	driverField := domain.InvalidField("driver_registration", "must have 1 to 8 digits")
	vehicleGarage := domain.GarageMismatch(domain.Vehicle, "50601", "GAR02", "GAR01")
	tests := []struct {
		name           string
		err            error
		wantErrors     []httpx.Detail
		wantViolations []httpx.Detail
	}{
		{"viagem inexistente: sem lista", domain.TripNotFound("V9"), nil, nil},
		{"viagem cancelada: sem lista", domain.TripCancelled("V1"), nil, nil},
		{"um erro do corpo", error(driverField), []httpx.Detail{
			{Code: "invalid_field", Message: "driver_registration must have 1 to 8 digits", Field: "driver_registration"},
		}, nil},
		{"dois erros do corpo", domain.ResourceErrors(domain.UnknownResource(domain.Driver, "99999"), vehicleGarage), []httpx.Detail{
			{Code: "unknown_driver", Message: "driver 99999 not found", Field: "driver_registration"},
			{Code: "vehicle_garage_mismatch", Message: "vehicle 50601 belongs to garage GAR02, trip belongs to GAR01", Field: "vehicle_prefix"},
		}, nil},
		{"várias violações", domain.Violations([]domain.Conflict{{Rule: domain.ErrDriverOverlap, With: "V2"}, {Rule: domain.ErrVehicleOverlap, With: "V3"}}), nil, []httpx.Detail{
			{Code: "driver_overlap", Message: "driver is already allocated to overlapping trip V2", ConflictingTrip: "V2"},
			{Code: "vehicle_overlap", Message: "vehicle is already allocated to overlapping trip V3", ConflictingTrip: "V3"},
		}},
		{"23P01: violação sem viagem", domain.ConstraintConflict(domain.Driver), nil, []httpx.Detail{
			{Code: "driver_overlap", Message: "driver is already allocated to an overlapping trip"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var he *httpx.Error
			if !errors.As(toHTTP(tt.err), &he) {
				t.Fatalf("toHTTP(%v) não é *httpx.Error", tt.err)
			}
			if !slices.Equal(he.Errors, tt.wantErrors) || !slices.Equal(he.Violations, tt.wantViolations) {
				t.Fatalf("errors = %+v, violations = %+v; want %+v, %+v", he.Errors, he.Violations, tt.wantErrors, tt.wantViolations)
			}
			if first := slices.Concat(he.Errors, he.Violations); len(first) > 0 && (first[0].Code != he.Code || first[0].Message != he.Message) {
				t.Errorf("error = %s %q, want igual ao primeiro item %+v", he.Code, he.Message, first[0])
			}
		})
	}
}
