package domain

import (
	"errors"
	"strings"
	"testing"
)

func validAssignment() Assignment {
	return Assignment{DriverRegistration: "12345", VehiclePrefix: "40512"}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*Assignment)
		wantField string // vazio = espera nil
	}{
		{"pedido do contrato", func(*Assignment) {}, ""},

		{"driver_registration com 5 dígitos passa", func(r *Assignment) { r.DriverRegistration = "12345" }, ""},
		{"driver_registration com 8 dígitos passa", func(r *Assignment) { r.DriverRegistration = "87654321" }, ""},
		{"driver_registration com 1 dígito passa", func(r *Assignment) { r.DriverRegistration = "7" }, ""},
		{"driver_registration vazio", func(r *Assignment) { r.DriverRegistration = "" }, "driver_registration"},
		{"driver_registration com 9 dígitos", func(r *Assignment) { r.DriverRegistration = "123456789" }, "driver_registration"},
		{"driver_registration com letra", func(r *Assignment) { r.DriverRegistration = "1234A" }, "driver_registration"},
		{"driver_registration com espaço", func(r *Assignment) { r.DriverRegistration = "123 45" }, "driver_registration"},
		{"driver_registration com espaço nas pontas", func(r *Assignment) { r.DriverRegistration = " 12345" }, "driver_registration"},
		{"driver_registration com dígito não ASCII", func(r *Assignment) { r.DriverRegistration = "١٢٣" }, "driver_registration"},
		{"driver_registration com quebra de linha no fim", func(r *Assignment) { r.DriverRegistration = "12345\n" }, "driver_registration"},

		{"vehicle_prefix com 6 caracteres passa", func(r *Assignment) { r.VehiclePrefix = "A1B2C3" }, ""},
		{"vehicle_prefix com 6 runes multibyte passa", func(r *Assignment) { r.VehiclePrefix = "ÁÉÍÓÚÇ" }, ""},
		{"vehicle_prefix vazio", func(r *Assignment) { r.VehiclePrefix = "" }, "vehicle_prefix"},
		{"vehicle_prefix com 7 caracteres", func(r *Assignment) { r.VehiclePrefix = "A1B2C3D" }, "vehicle_prefix"},
		{"vehicle_prefix com 7 runes multibyte", func(r *Assignment) { r.VehiclePrefix = strings.Repeat("ç", 7) }, "vehicle_prefix"},
		{"vehicle_prefix com espaço à esquerda", func(r *Assignment) { r.VehiclePrefix = " 40512" }, "vehicle_prefix"},
		{"vehicle_prefix com espaço à direita", func(r *Assignment) { r.VehiclePrefix = "40512 " }, "vehicle_prefix"},
		{"vehicle_prefix só com espaços", func(r *Assignment) { r.VehiclePrefix = "   " }, "vehicle_prefix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := validAssignment()
			tt.mutate(&a)
			err := a.Validate()
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			// O 422 invalid_field vem da tabela do http.go (TestErrorTable).
			var got *Error
			if !errors.As(err, &got) || !errors.Is(err, ErrInvalidField) {
				t.Fatalf("Validate() = %v, want ErrInvalidField em %s", err, tt.wantField)
			}
			if !strings.Contains(got.Message, tt.wantField) {
				t.Errorf("Message = %q, deveria citar %s", got.Message, tt.wantField)
			}
		})
	}
}

// Com os dois campos inválidos, Validate devolve os dois, motorista primeiro,
// e errors.As enxerga o primeiro.
func TestValidate_BothFields(t *testing.T) {
	err := Assignment{DriverRegistration: "", VehiclePrefix: "A1B2C3D"}.Validate()
	var es Errors
	if !errors.As(err, &es) || len(es) != 2 {
		t.Fatalf("Validate() = %#v, want Errors com 2 itens", err)
	}
	for i, want := range []string{"driver_registration", "vehicle_prefix"} {
		if es[i].Field != want || !errors.Is(es[i], ErrInvalidField) || !strings.HasPrefix(es[i].Message, want) {
			t.Errorf("errors[%d] = %+v, want invalid_field em %s", i, *es[i], want)
		}
	}
	var first *Error
	if !errors.As(err, &first) || first != es[0] || err.Error() != es[0].Message {
		t.Errorf("o primeiro erro deveria ser errors[0]; As = %+v, Error() = %q", first, err.Error())
	}
}
