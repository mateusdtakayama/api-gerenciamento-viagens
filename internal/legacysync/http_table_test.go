package legacysync

import (
	"errors"
	"testing"

	dispatchdomain "mplan/internal/dispatch/domain"
	"mplan/internal/legacysync/domain"
)

// Cada regra do item sai com o code do contrato, com a mensagem e o campo do
// domínio.
func TestItemErrorTable(t *testing.T) {
	tests := []struct {
		rule     error
		wantCode string
	}{
		{domain.ErrInvalidField, "invalid_field"},
		{domain.ErrInvalidLocalTime, "invalid_local_time"},
		{domain.ErrUnknownTerminal, "unknown_terminal"},
		{domain.ErrUnknownGarage, "unknown_garage"},
		{domain.ErrInvalidInterval, "invalid_interval"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			got := toItemError(&domain.ItemError{Rule: tt.rule, Field: "status", Message: "msg"})
			want := itemErrorDTO{Code: tt.wantCode, Message: "msg", Field: "status"}
			if got == nil || *got != want {
				t.Errorf("toItemError = %+v, want %+v", got, want)
			}
		})
	}
}

func TestItemErrorTable_NilAndUnknown(t *testing.T) {
	if got := toItemError(nil); got != nil {
		t.Errorf("toItemError(nil) = %+v, want nil", got)
	}
	got := toItemError(&domain.ItemError{Rule: errors.New("regra sem code"), Message: "detalhe interno"})
	if got == nil || *got != (itemErrorDTO{Code: "internal_error", Message: "unexpected error"}) {
		t.Errorf("regra sem code = %+v, want internal_error sem detalhe", got)
	}
}

// O motivo da liberação usa os codes da alocação; o cancelamento pelo legado
// sai como trip_cancelled.
func TestToReason(t *testing.T) {
	if got := toReason(nil); got != nil {
		t.Errorf("toReason(nil) = %+v, want nil", got)
	}
	tests := []struct {
		name   string
		reason error
		want   reasonDTO
	}{
		{"cancelamento pelo legado", domain.ErrReleasedByCancellation, reasonDTO{"trip_cancelled", "trip was cancelled by the legacy system"}},
		{"descanso", dispatchdomain.Conflict{Rule: dispatchdomain.ErrDriverRest, With: "V2"}.Err(),
			reasonDTO{"driver_rest_violation", "driver would not have the minimum rest relative to trip V2"}},
		{"garagem", dispatchdomain.GarageMismatch(dispatchdomain.Driver, "12345", "GAR01", "GAR02"),
			reasonDTO{"driver_garage_mismatch", "driver 12345 belongs to garage GAR01, trip belongs to GAR02"}},
		{"sem code", errors.New("outra coisa"), reasonDTO{"internal_error", "unexpected error"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toReason(tt.reason); got == nil || *got != tt.want {
				t.Errorf("toReason = %+v, want %+v", got, tt.want)
			}
		})
	}
}
