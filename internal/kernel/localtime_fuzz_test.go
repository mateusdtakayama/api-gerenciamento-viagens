package kernel

import (
	"errors"
	"testing"
	"time"
)

// Fusos do seed, mais um com horário de verão no passado (Sao_Paulo em
// 2018–2019 tem horários inexistentes e ambíguos).
var fuzzZones = []string{"America/Sao_Paulo", "America/Fortaleza", "America/Cuiaba", "America/Porto_Velho", "America/Manaus", "UTC"}

// FuzzToUTC: nunca dá panic; toda entrada aceita está exatamente em
// AAAA-MM-DDThh:mm:ss e volta igual quando o resultado é mostrado no fuso;
// toda recusa é um dos três erros do kernel. O make test roda só o corpus
// semente; para gerar entradas: go test -fuzz=FuzzToUTC -fuzztime=30s ./internal/kernel
func FuzzToUTC(f *testing.F) {
	for _, seed := range []struct {
		local string
		zone  uint8
	}{
		{"2026-12-01T20:00:00", 2},
		{"2026-12-02T11:00:00", 0},
		{"2018-11-04T00:30:00", 0}, // inexistente
		{"2019-02-16T23:30:00", 0}, // ambíguo
		{"2026-12-01T20:00:00.5", 0},
		{"2026-12-01T20:00:00Z", 0},
		{"2026-12-01 20:00:00", 0},
		{"2026-02-30T10:00:00", 1},
		{"", 3},
		{"0000-01-01T00:00:00", 4},
		{"9999-12-31T23:59:59", 5},
	} {
		f.Add(seed.local, seed.zone)
	}
	locs := make([]*time.Location, len(fuzzZones))
	for i, name := range fuzzZones {
		loc, err := time.LoadLocation(name)
		if err != nil {
			f.Fatalf("LoadLocation(%q): %v", name, err)
		}
		locs[i] = loc
	}

	f.Fuzz(func(t *testing.T, local string, zone uint8) {
		loc := locs[int(zone)%len(locs)]
		got, err := ToUTC(local, loc)
		if err != nil {
			if !errors.Is(err, ErrLocalTimeFormat) && !errors.Is(err, ErrNonexistentLocalTime) && !errors.Is(err, ErrAmbiguousLocalTime) {
				t.Fatalf("ToUTC(%q, %s): erro fora do kernel: %v", local, loc, err)
			}
			return
		}
		if got.Location() != time.UTC {
			t.Fatalf("ToUTC(%q, %s) = %v, want em UTC", local, loc, got)
		}
		if back := got.In(loc).Format(localLayout); back != local {
			t.Fatalf("ToUTC(%q, %s) = %v; no fuso vira %q, want a entrada", local, loc, got, back)
		}
	})
}
