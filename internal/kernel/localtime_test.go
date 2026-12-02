package kernel

import (
	"errors"
	"testing"
	"time"
)

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q): %v", name, err)
	}
	return loc
}

func TestToUTC(t *testing.T) {
	cases := []struct {
		name    string
		zone    string
		local   string
		want    time.Time
		wantErr error
	}{
		// Os 6 fusos do seed (BSB e GYN usam America/Sao_Paulo) em 2026-12-01.
		{"BSB -03", "America/Sao_Paulo", "2026-12-01T20:00:00", time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC), nil},
		{"GYN -03", "America/Sao_Paulo", "2026-12-01T06:15:30", time.Date(2026, 12, 1, 9, 15, 30, 0, time.UTC), nil},
		{"FOR -03", "America/Fortaleza", "2026-12-01T20:00:00", time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC), nil},
		{"CBA -04", "America/Cuiaba", "2026-12-01T20:00:00", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), nil},
		{"PVH -04", "America/Porto_Velho", "2026-12-01T20:00:00", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), nil},
		{"MAO -04", "America/Manaus", "2026-12-01T08:00:00", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), nil},

		// Horário de verão (tzdata histórico de São Paulo).
		{"inexistente no salto do DST", "America/Sao_Paulo", "2018-11-04T00:30:00", time.Time{}, ErrNonexistentLocalTime},
		{"ambíguo no fim do DST", "America/Sao_Paulo", "2019-02-16T23:30:00", time.Time{}, ErrAmbiguousLocalTime},
		{"logo após o fim do DST não é ambíguo", "America/Sao_Paulo", "2019-02-17T00:30:00", time.Date(2019, 2, 17, 3, 30, 0, 0, time.UTC), nil},

		// Formato estrito.
		{"sufixo Z", "America/Sao_Paulo", "2026-12-01T20:00:00Z", time.Time{}, ErrLocalTimeFormat},
		{"com offset", "America/Sao_Paulo", "2026-12-01T20:00:00-03:00", time.Time{}, ErrLocalTimeFormat},
		{"fração de segundo", "America/Sao_Paulo", "2026-12-01T20:00:00.5", time.Time{}, ErrLocalTimeFormat},
		{"data inválida", "America/Sao_Paulo", "2026-02-30T10:00:00", time.Time{}, ErrLocalTimeFormat},
		{"string vazia", "America/Sao_Paulo", "", time.Time{}, ErrLocalTimeFormat},
		{"sem segundos", "America/Sao_Paulo", "2026-12-01T20:00", time.Time{}, ErrLocalTimeFormat},
		{"separador espaço", "America/Sao_Paulo", "2026-12-01 20:00:00", time.Time{}, ErrLocalTimeFormat},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ToUTC(tc.local, mustLoad(t, tc.zone))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if !got.Equal(tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if got.Location() != time.UTC {
				t.Errorf("location = %v, want UTC", got.Location())
			}
		})
	}
}

func TestLocalDate(t *testing.T) {
	cases := []struct {
		name    string
		zone    string
		instant time.Time
		want    time.Time
	}{
		{"CBA 20:00 passa da meia-noite UTC", "America/Cuiaba", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{"SP 23:59 local", "America/Sao_Paulo", time.Date(2026, 12, 2, 2, 59, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{"MAO após meia-noite local", "America/Manaus", time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LocalDate(tc.instant, mustLoad(t, tc.zone))
			if !got.Equal(tc.want) || got.Location() != time.UTC {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestToUTCThenLocalDate(t *testing.T) {
	loc := mustLoad(t, "America/Cuiaba")
	utc, err := ToUTC("2026-12-01T20:00:00", loc)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := LocalDate(utc, loc), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
