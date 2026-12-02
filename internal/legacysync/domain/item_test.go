package domain

import (
	"errors"
	"strings"
	"testing"
)

func validInput() TripInput {
	return TripInput{
		ExternalID:  "V20261201001",
		GarageCode:  "GAR01",
		LineCode:    "L1020",
		Origin:      "CBA",
		Destination: "GYN",
		Departure:   "2026-12-01T20:00:00",
		Arrival:     "2026-12-02T11:00:00",
		Status:      "scheduled",
		UpdatedAt:   "2026-12-01T14:05:00Z",
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*TripInput)
		wantField string // vazio = espera nil
	}{
		{"item válido do enunciado", func(*TripInput) {}, ""},
		{"status cancelled passa", func(in *TripInput) { in.Status = "cancelled" }, ""},
		{"updated_at com -03:00 passa", func(in *TripInput) { in.UpdatedAt = "2026-12-01T11:05:00-03:00" }, ""},
		{"departure/arrival não são validados aqui", func(in *TripInput) { in.Departure = "lixo"; in.Arrival = "" }, ""},

		{"external_id vazio", func(in *TripInput) { in.ExternalID = "" }, "external_id"},
		{"external_id com 12 caracteres passa", func(in *TripInput) { in.ExternalID = strings.Repeat("A", 12) }, ""},
		{"external_id com 13 caracteres", func(in *TripInput) { in.ExternalID = strings.Repeat("A", 13) }, "external_id"},
		{"external_id com acento", func(in *TripInput) { in.ExternalID = "V2026120100Ç" }, "external_id"},
		{"external_id com caractere de controle", func(in *TripInput) { in.ExternalID = "V2026\x7F01" }, "external_id"},
		{"external_id com espaço e til no meio passa", func(in *TripInput) { in.ExternalID = "V 2026~01" }, ""},
		{"external_id com espaço à esquerda", func(in *TripInput) { in.ExternalID = " V1" }, "external_id"},

		{"garage_code vazio", func(in *TripInput) { in.GarageCode = "" }, "garage_code"},
		{"garage_code com 6 caracteres passa", func(in *TripInput) { in.GarageCode = "GAR001" }, ""},
		{"garage_code com 7 caracteres", func(in *TripInput) { in.GarageCode = "GAR0001" }, "garage_code"},
		{"garage_code com acento", func(in *TripInput) { in.GarageCode = "GARÇ1" }, "garage_code"},
		{"garage_code com espaço à direita", func(in *TripInput) { in.GarageCode = "GAR01 " }, "garage_code"},

		{"line_code vazio", func(in *TripInput) { in.LineCode = "" }, "line_code"},
		{"line_code com 6 caracteres passa", func(in *TripInput) { in.LineCode = "L10200" }, ""},
		{"line_code com 7 caracteres", func(in *TripInput) { in.LineCode = "L102000" }, "line_code"},
		{"line_code com tab nas pontas", func(in *TripInput) { in.LineCode = "\tL1020" }, "line_code"},
		{"line_code com acento", func(in *TripInput) { in.LineCode = "L1Ç20" }, "line_code"},
		{"line_code com tab no meio", func(in *TripInput) { in.LineCode = "L1\t20" }, "line_code"},

		{"origin vazio", func(in *TripInput) { in.Origin = "" }, "origin"},
		{"origin com espaço", func(in *TripInput) { in.Origin = "CBA " }, "origin"},
		{"destination vazio", func(in *TripInput) { in.Destination = "" }, "destination"},
		{"destination com espaço", func(in *TripInput) { in.Destination = " GYN" }, "destination"},

		{"status vazio", func(in *TripInput) { in.Status = "" }, "status"},
		{"status desconhecido", func(in *TripInput) { in.Status = "done" }, "status"},
		{"status com caixa diferente", func(in *TripInput) { in.Status = "Scheduled" }, "status"},
		{"status com espaço", func(in *TripInput) { in.Status = "scheduled " }, "status"},

		{"updated_at sem offset", func(in *TripInput) { in.UpdatedAt = "2026-12-01T14:05:00" }, "updated_at"},
		{"updated_at malformado", func(in *TripInput) { in.UpdatedAt = "01/12/2026 14:05" }, "updated_at"},
		{"updated_at vazio", func(in *TripInput) { in.UpdatedAt = "" }, "updated_at"},
		{"updated_at com espaço", func(in *TripInput) { in.UpdatedAt = " 2026-12-01T14:05:00Z" }, "updated_at"},

		{"origin igual a destination", func(in *TripInput) { in.Destination = "CBA" }, "destination"},

		{"primeiro erro vence: external_id antes de status", func(in *TripInput) { in.ExternalID = ""; in.Status = "x" }, "external_id"},
		{"primeiro erro vence: updated_at antes de origin=destination", func(in *TripInput) { in.UpdatedAt = "x"; in.Destination = "CBA" }, "updated_at"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := validInput()
			tt.mutate(&in)

			errs := Validate(in)

			if tt.wantField == "" {
				if len(errs) > 0 {
					t.Fatalf("Validate() = %+v, want nenhum erro", *errs[0])
				}
				return
			}
			if len(errs) == 0 {
				t.Fatalf("Validate() = nenhum erro, want invalid_field/%s", tt.wantField)
			}
			got := errs[0]
			if !errors.Is(got, ErrInvalidField) {
				t.Errorf("Rule = %v, want ErrInvalidField", got.Rule)
			}
			if got.Field != tt.wantField {
				t.Errorf("Field = %q, want %q", got.Field, tt.wantField)
			}
			if got.Message == "" {
				t.Error("Message vazio")
			}
		})
	}
}

// Todos os erros de formato saem juntos, um por campo, na ordem dos campos.
func TestValidate_AllErrors(t *testing.T) {
	in := validInput()
	in.ExternalID = ""
	in.LineCode = "L1Ç20"
	in.Status = "done"
	in.UpdatedAt = "ontem"
	errs := Validate(in)
	want := []string{"external_id", "line_code", "status", "updated_at"}
	if len(errs) != len(want) {
		t.Fatalf("Validate() = %d erros, want %d: %+v", len(errs), len(want), errs)
	}
	for i, f := range want {
		if errs[i].Field != f || !errors.Is(errs[i], ErrInvalidField) {
			t.Errorf("errs[%d] = %+v, want invalid_field em %s", i, *errs[i], f)
		}
	}
}

// origin = destination só é checado quando os dois campos têm formato válido.
func TestValidate_OriginDestinationOnlyWhenBothValid(t *testing.T) {
	in := validInput()
	in.Origin, in.Destination = " CBA", " CBA"
	errs := Validate(in)
	if len(errs) != 2 || errs[0].Field != "origin" || errs[1].Field != "destination" ||
		strings.Contains(errs[1].Message, "differ") {
		t.Fatalf("Validate() = %+v, want só os erros de espaço em origin e destination", errs)
	}
}
