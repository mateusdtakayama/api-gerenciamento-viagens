package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"mplan/internal/kernel"
)

func testRefs(t *testing.T) References {
	t.Helper()
	zones := map[string]string{
		"BSB": "America/Sao_Paulo",
		"GYN": "America/Sao_Paulo",
		"FOR": "America/Fortaleza",
		"CBA": "America/Cuiaba",
		"PVH": "America/Porto_Velho",
		"MAO": "America/Manaus",
	}
	z, err := kernel.NewZones(zones)
	if err != nil {
		t.Fatalf("NewZones: %v", err)
	}
	return References{
		Zones:   z,
		Garages: map[string]bool{"GAR01": true, "GAR02": true},
	}
}

// baseInput é o exemplo do enunciado: CBA 20:00 → GYN 11:00 do dia seguinte.
func baseInput() TripInput {
	return TripInput{
		ExternalID:  "V0001",
		GarageCode:  "GAR01",
		LineCode:    "L100",
		Origin:      "CBA",
		Destination: "GYN",
		Departure:   "2026-12-01T20:00:00",
		Arrival:     "2026-12-02T11:00:00",
		Status:      "scheduled",
		UpdatedAt:   "2026-12-01T14:05:00Z",
	}
}

func mustUTC(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return v.UTC()
}

func TestResolveOK(t *testing.T) {
	refs := testRefs(t)
	tests := []struct {
		name          string
		mod           func(*TripInput)
		wantDeparture string
		wantArrival   string
		wantLocalDate string
		wantUpdatedAt string
	}{
		{
			name:          "exemplo do enunciado CBA para GYN",
			mod:           func(*TripInput) {},
			wantDeparture: "2026-12-02T00:00:00Z",
			wantArrival:   "2026-12-02T14:00:00Z",
			wantLocalDate: "2026-12-01",
			wantUpdatedAt: "2026-12-01T14:05:00Z",
		},
		{
			name: "fusos diferentes MAO para FOR",
			mod: func(in *TripInput) {
				in.Origin, in.Destination = "MAO", "FOR"
				in.Departure, in.Arrival = "2026-12-01T22:00:00", "2026-12-02T08:00:00"
			},
			wantDeparture: "2026-12-02T02:00:00Z",
			wantArrival:   "2026-12-02T11:00:00Z",
			wantLocalDate: "2026-12-01",
			wantUpdatedAt: "2026-12-01T14:05:00Z",
		},
		{
			name: "updated_at com offset -03:00 normalizado para UTC",
			mod: func(in *TripInput) {
				in.UpdatedAt = "2026-12-01T11:05:00-03:00"
			},
			wantDeparture: "2026-12-02T00:00:00Z",
			wantArrival:   "2026-12-02T14:00:00Z",
			wantLocalDate: "2026-12-01",
			wantUpdatedAt: "2026-12-01T14:05:00Z",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInput()
			tt.mod(&in)
			got, ierrs := Resolve(in, refs)
			if len(ierrs) > 0 {
				t.Fatalf("Resolve() erro inesperado: %+v", *ierrs[0])
			}
			if got.ExternalID != in.ExternalID || got.GarageCode != in.GarageCode || got.LineCode != in.LineCode ||
				got.OriginCode != in.Origin || got.DestinationCode != in.Destination || got.Status != kernel.TripStatus(in.Status) {
				t.Errorf("campos copiados divergentes: %+v", got)
			}
			if want := mustUTC(t, tt.wantDeparture); !got.Departure.Equal(want) || got.Departure.Location() != time.UTC {
				t.Errorf("Departure = %v, want %v (UTC)", got.Departure, want)
			}
			if want := mustUTC(t, tt.wantArrival); !got.Arrival.Equal(want) || got.Arrival.Location() != time.UTC {
				t.Errorf("Arrival = %v, want %v (UTC)", got.Arrival, want)
			}
			if d := got.DepartureLocalDate.Format("2006-01-02"); d != tt.wantLocalDate {
				t.Errorf("DepartureLocalDate = %s, want %s", d, tt.wantLocalDate)
			}
			if want := mustUTC(t, tt.wantUpdatedAt); !got.SourceUpdatedAt.Equal(want) || got.SourceUpdatedAt.Location() != time.UTC {
				t.Errorf("SourceUpdatedAt = %v, want %v (UTC)", got.SourceUpdatedAt, want)
			}
		})
	}
}

func TestResolveErrors(t *testing.T) {
	refs := testRefs(t)
	tests := []struct {
		name      string
		mod       func(*TripInput)
		wantRule  error
		wantField string
		wantMsg   string // trecho esperado na mensagem
	}{
		{"garagem desconhecida", func(in *TripInput) { in.GarageCode = "GAR99" }, ErrUnknownGarage, "garage_code", "GAR99"},
		{"origem desconhecida", func(in *TripInput) { in.Origin = "XYZ" }, ErrUnknownTerminal, "origin", "XYZ"},
		{"destino desconhecido", func(in *TripInput) { in.Destination = "XYZ" }, ErrUnknownTerminal, "destination", "XYZ"},
		{"garagem tem prioridade sobre terminal", func(in *TripInput) { in.GarageCode = "GAR99"; in.Origin = "XYZ" }, ErrUnknownGarage, "garage_code", ""},
		{"origem tem prioridade sobre destino", func(in *TripInput) { in.Origin = "XYZ"; in.Destination = "ABC" }, ErrUnknownTerminal, "origin", ""},
		{"partida com formato inválido", func(in *TripInput) { in.Departure = "2026-12-01 20:00" }, ErrInvalidLocalTime, "departure", "invalid format"},
		{"partida com espaço nas pontas", func(in *TripInput) { in.Departure = " 2026-12-01T20:00:00" }, ErrInvalidLocalTime, "departure", "invalid format"},
		{"chegada com espaço nas pontas", func(in *TripInput) { in.Arrival = "2026-12-02T11:00:00 " }, ErrInvalidLocalTime, "arrival", "invalid format"},
		{"partida inexistente (início do horário de verão)", func(in *TripInput) {
			in.Origin, in.Destination = "BSB", "FOR"
			in.Departure, in.Arrival = "2018-11-04T00:30:00", "2018-11-04T10:00:00"
		}, ErrInvalidLocalTime, "departure", "nonexistent"},
		{"partida ambígua (fim do horário de verão)", func(in *TripInput) {
			in.Origin, in.Destination = "BSB", "FOR"
			in.Departure, in.Arrival = "2019-02-16T23:30:00", "2019-02-17T10:00:00"
		}, ErrInvalidLocalTime, "departure", "ambiguous"},
		{"chegada com formato inválido", func(in *TripInput) { in.Arrival = "2026-12-02T11:00:00Z" }, ErrInvalidLocalTime, "arrival", "invalid format"},
		{"chegada inexistente", func(in *TripInput) {
			in.Origin, in.Destination = "FOR", "BSB"
			in.Departure, in.Arrival = "2018-11-03T20:00:00", "2018-11-04T00:30:00"
		}, ErrInvalidLocalTime, "arrival", "nonexistent"},
		{"chegada ambígua", func(in *TripInput) {
			in.Origin, in.Destination = "FOR", "BSB"
			in.Departure, in.Arrival = "2019-02-16T18:00:00", "2019-02-16T23:30:00"
		}, ErrInvalidLocalTime, "arrival", "ambiguous"},
		{"chegada igual à partida", func(in *TripInput) { in.Arrival = "2026-12-01T21:00:00" }, ErrInvalidInterval, "arrival", ""},
		{"chegada antes da partida", func(in *TripInput) { in.Arrival = "2026-12-01T19:00:00" }, ErrInvalidInterval, "arrival", ""},
		{"parede da chegada maior mas UTC anterior", func(in *TripInput) {
			in.Origin, in.Destination = "MAO", "FOR"
			in.Departure, in.Arrival = "2026-12-01T10:00:00", "2026-12-01T10:30:00"
		}, ErrInvalidInterval, "arrival", ""},
		// PVH 10:00 (-04:00) = 14:00Z; BSB 10:30 (-03:00) = 13:30Z: chega antes de partir.
		{"PVH 10:00 para BSB 10:30 chega antes de partir", func(in *TripInput) {
			in.Origin, in.Destination = "PVH", "BSB"
			in.Departure, in.Arrival = "2026-12-01T10:00:00", "2026-12-01T10:30:00"
		}, ErrInvalidInterval, "arrival", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInput()
			tt.mod(&in)
			if verr := Validate(in); verr != nil {
				t.Fatalf("pré-condição: Validate() = %+v", verr)
			}
			_, ierrs := Resolve(in, refs)
			if len(ierrs) == 0 {
				t.Fatalf("Resolve() = nenhum erro, want rule %v", tt.wantRule)
			}
			ierr := ierrs[0]
			if !errors.Is(ierr, tt.wantRule) || ierr.Field != tt.wantField {
				t.Errorf("Resolve() = %+v, want rule %v field %s", ierr, tt.wantRule, tt.wantField)
			}
			if tt.wantMsg != "" && !strings.Contains(ierr.Message, tt.wantMsg) {
				t.Errorf("Message = %q, want conter %q", ierr.Message, tt.wantMsg)
			}
		})
	}
}

// Resolve não pode depender de Validate ter rodado: um updated_at inválido
// viraria o instante zero e seria tratado como a versão mais antiga possível.
func TestResolveRejectsInvalidUpdatedAt(t *testing.T) {
	in := baseInput()
	in.UpdatedAt = "2026-12-01 14:05:00"
	_, ierrs := Resolve(in, testRefs(t))
	if len(ierrs) != 1 || !errors.Is(ierrs[0], ErrInvalidField) || ierrs[0].Field != "updated_at" {
		t.Fatalf("Resolve() = %+v, want só invalid_field em updated_at", ierrs)
	}
}

// O Postgres guarda microssegundos: Resolve corta o resto para que a
// comparação no Apply use o mesmo valor que fica gravado.
func TestResolveTruncatesUpdatedAtToMicroseconds(t *testing.T) {
	tests := []struct {
		in   string
		want time.Time
	}{
		{"2026-12-01T14:05:00.1234564Z", time.Date(2026, 12, 1, 14, 5, 0, 123456000, time.UTC)},
		{"2026-12-01T14:05:00.999999999Z", time.Date(2026, 12, 1, 14, 5, 0, 999999000, time.UTC)},
		{"2026-12-01T11:05:00.0000009-03:00", time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC)},
		{"2026-12-01T14:05:00.123456Z", time.Date(2026, 12, 1, 14, 5, 0, 123456000, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			in := baseInput()
			in.UpdatedAt = tt.in
			got, ierrs := Resolve(in, testRefs(t))
			if len(ierrs) > 0 {
				t.Fatalf("Resolve() error = %+v", *ierrs[0])
			}
			if !got.SourceUpdatedAt.Equal(tt.want) {
				t.Errorf("SourceUpdatedAt = %v, want %v", got.SourceUpdatedAt, tt.want)
			}
		})
	}
}

// Todos os erros de resolução saem juntos. A partida não é convertida sem
// origem conhecida, e o intervalo só é checado com os dois horários válidos.
func TestResolve_AllErrors(t *testing.T) {
	refs := testRefs(t)
	tests := []struct {
		name   string
		mutate func(*TripInput)
		want   []string // Field de cada erro, em ordem
	}{
		{"garagem, origem e destino", func(in *TripInput) { in.GarageCode = "GAR99"; in.Origin = "XYZ"; in.Destination = "ABC" },
			[]string{"garage_code", "origin", "destination"}},
		{"origem desconhecida não converte a partida", func(in *TripInput) { in.Origin = "XYZ"; in.Departure = "lixo" },
			[]string{"origin"}},
		{"partida e chegada inválidas, sem intervalo", func(in *TripInput) { in.Departure = "lixo"; in.Arrival = "lixo" },
			[]string{"departure", "arrival"}},
		{"garagem desconhecida e intervalo invertido", func(in *TripInput) { in.GarageCode = "GAR99"; in.Arrival = "2026-12-01T19:00:00" },
			[]string{"garage_code", "arrival"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInput()
			tt.mutate(&in)
			_, errs := Resolve(in, refs)
			got := make([]string, len(errs))
			for i, e := range errs {
				got[i] = e.Field
			}
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("campos = %v, want %v", got, tt.want)
			}
		})
	}
}
