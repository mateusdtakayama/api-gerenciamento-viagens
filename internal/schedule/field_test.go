package schedule

import (
	"strings"
	"testing"
)

// fieldCase é um caso de formatação: want vazio com wantErr = espera erro.
type fieldCase struct {
	name    string
	got     func() (string, error)
	want    string
	wantErr bool
}

func runFieldCases(t *testing.T, field string, tests []fieldCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.got()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("esperava erro, veio %q", got)
				}
				if !strings.Contains(err.Error(), field) {
					t.Errorf("erro %q não cita o campo %q", err, field)
				}
				if got != "" {
					t.Errorf("com erro esperava string vazia, veio %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("erro inesperado: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAlpha(t *testing.T) {
	const field = "line_code"
	a := func(v string, w int) func() (string, error) {
		return func() (string, error) { return alpha(field, v, w) }
	}
	runFieldCases(t, field, []fieldCase{
		// Alinhado à esquerda, brancos à direita.
		{"completa com espaços", a("GAR01", 6), "GAR01 ", false},
		{"vazio vira só espaços", a("", 3), "   ", false},
		{"largura exata", a("A1B2C3", 6), "A1B2C3", false},
		{"limites do ASCII imprimível", a(" ~", 2), " ~", false},

		// Estrito, sem truncar.
		{"7 chars em width 6", a("A1B2C3D", 6), "", true},
		{"não ASCII", a("ÇA12", 6), "", true},
		{"quebra de linha", a("A\nB", 6), "", true},
		{"tab", a("A\tB", 6), "", true},
		{"DEL", a("A\x7fB", 6), "", true},
	})
}

func TestNum(t *testing.T) {
	const field = "sequence"
	n := func(v, w int) func() (string, error) {
		return func() (string, error) { return num(field, v, w) }
	}
	runFieldCases(t, field, []fieldCase{
		// Alinhado à direita, zeros à esquerda.
		{"um", n(1, 6), "000001", false},
		{"zero", n(0, 6), "000000", false},
		{"máximo da largura", n(999999, 6), "999999", false},

		{"passa da largura", n(1000000, 6), "", true},
		{"negativo", n(-1, 6), "", true},
	})
}

func TestNumStr(t *testing.T) {
	const field = "driver_registration"
	s := func(v string, w int) func() (string, error) {
		return func() (string, error) { return numStr(field, v, w) }
	}
	runFieldCases(t, field, []fieldCase{
		{"completa com zeros", s("12345", 8), "00012345", false},
		{"largura exata", s("87654321", 8), "87654321", false},
		{"zeros à esquerda preservados", s("007", 4), "0007", false},

		{"passa da largura", s("123456789", 8), "", true},
		{"vazio", s("", 8), "", true},
		{"letra no meio", s("12a45", 8), "", true},
		{"sinal negativo", s("-1", 8), "", true},
		{"espaço à esquerda", s(" 123", 8), "", true},
		{"dígito não ASCII", s("١٢٣", 8), "", true},
	})
}
