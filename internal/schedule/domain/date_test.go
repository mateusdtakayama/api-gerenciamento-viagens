package domain

import (
	"errors"
	"testing"
	"time"
)

func TestParseDate(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    time.Time
		wantErr error
	}{
		// Datas de calendário válidas.
		{"data comum", "2026-12-01", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), nil},
		{"29/02 em ano bissexto", "2028-02-29", time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC), nil},
		{"último dia de mês longo", "2026-01-31", time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC), nil},

		// Formato estrito.
		{"vazio", "", time.Time{}, ErrInvalidDate},
		{"formato brasileiro", "01/12/2026", time.Time{}, ErrInvalidDate},
		{"mês sem zero à esquerda", "2026-1-01", time.Time{}, ErrInvalidDate},
		{"dia sem zero à esquerda", "2026-12-1", time.Time{}, ErrInvalidDate},
		{"com horário", "2026-12-01T00:00:00", time.Time{}, ErrInvalidDate},
		{"espaço à esquerda", " 2026-12-01", time.Time{}, ErrInvalidDate},
		{"espaço à direita", "2026-12-01 ", time.Time{}, ErrInvalidDate},

		// Datas inexistentes.
		{"mês 13", "2026-13-01", time.Time{}, ErrInvalidDate},
		{"30/02", "2026-02-30", time.Time{}, ErrInvalidDate},
		{"29/02 em ano não bissexto", "2026-02-29", time.Time{}, ErrInvalidDate},
		{"mês zero", "2026-00-10", time.Time{}, ErrInvalidDate},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDate(tc.in)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ParseDate(%q) err = %v, want %v", tc.in, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseDate(%q) err = %v, want nil", tc.in, err)
			}
			if !got.Equal(tc.want) || got.Location() != time.UTC {
				t.Fatalf("ParseDate(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
