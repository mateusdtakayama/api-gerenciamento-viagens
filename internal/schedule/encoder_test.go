package schedule

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mplan/internal/schedule/domain"
)

var update = flag.Bool("update", false, "rewrite golden files")

// challengeLine é a linha de detalhe do enunciado, escrita à mão,
// para que o golden não se auto-aprove.
const challengeLine = "2000001V20261201001L1020 CBAGYN2026120120002026120211000001234540512 A          "

func loc(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load location %s: %v", name, err)
	}
	return l
}

var scheduleDate = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

var fixedGeneratedAt = time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC)

// challengeTrip é a viagem do enunciado: CBA 01/12 20:00 → GYN 02/12 11:00, alocada.
func challengeTrip(t *testing.T) domain.Trip {
	return domain.Trip{
		ExternalID:  "V20261201001",
		LineCode:    "L1020",
		Origin:      "CBA",
		Destination: "GYN",
		Departure:   time.Date(2026, 12, 1, 20, 0, 0, 0, loc(t, "America/Cuiaba")),
		Arrival:     time.Date(2026, 12, 2, 11, 0, 0, 0, loc(t, "America/Sao_Paulo")),
		Status:      "scheduled",
		Allocation:  &domain.Allocation{DriverRegistration: "12345", VehiclePrefix: "40512"},
	}
}

// fullFixture tem A, P, C, matrícula de 8 dígitos, prefixo de 6 e fusos
// diferentes, com partidas em ordem de instante.
func fullFixture(t *testing.T) []domain.Trip {
	sp := loc(t, "America/Sao_Paulo")
	fortaleza := loc(t, "America/Fortaleza")
	manaus := loc(t, "America/Manaus")
	pvh := loc(t, "America/Porto_Velho")
	return []domain.Trip{
		challengeTrip(t), // 2026-12-01T20:00-04:00 = 2026-12-02T00:00Z
		{
			ExternalID: "V20261201002", LineCode: "L2030", Origin: "BSB", Destination: "FOR",
			Departure: time.Date(2026, 12, 1, 21, 30, 0, 0, sp), // 00:30Z
			Arrival:   time.Date(2026, 12, 2, 9, 15, 0, 0, fortaleza),
			Status:    "scheduled",
		},
		{
			ExternalID: "V20261201003", LineCode: "L3040", Origin: "GYN", Destination: "BSB",
			Departure: time.Date(2026, 12, 1, 21, 45, 0, 0, sp), // 00:45Z
			Arrival:   time.Date(2026, 12, 2, 1, 15, 0, 0, sp),
			Status:    "cancelled",
		},
		{
			ExternalID: "V20261201004", LineCode: "L4050", Origin: "BSB", Destination: "CBA",
			Departure:  time.Date(2026, 12, 1, 21, 50, 0, 0, sp), // 00:50Z
			Arrival:    time.Date(2026, 12, 2, 6, 0, 0, 0, loc(t, "America/Cuiaba")),
			Status:     "scheduled",
			Allocation: &domain.Allocation{DriverRegistration: "87654321", VehiclePrefix: "A1B2C3"},
		},
		{
			ExternalID: "V20261201005", LineCode: "L5060", Origin: "MAO", Destination: "PVH",
			Departure:  time.Date(2026, 12, 1, 21, 0, 0, 0, manaus), // 01:00Z
			Arrival:    time.Date(2026, 12, 2, 8, 30, 0, 0, pvh),
			Status:     "scheduled",
			Allocation: &domain.Allocation{DriverRegistration: "23456", VehiclePrefix: "40513"},
		},
	}
}

var ruler = strings.Repeat("1234567890", lineWidth/10)

func assertGolden(t *testing.T, name string, out []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, out, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if bytes.Equal(out, want) {
		return
	}
	gotLines := strings.Split(string(out), "\n")
	wantLines := strings.Split(string(want), "\n")
	for i := 0; i < max(len(gotLines), len(wantLines)); i++ {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			t.Fatalf("golden %s difere na linha %d:\n      %s\ngot:  %q\nwant: %q", name, i+1, ruler, g, w)
		}
	}
	t.Fatalf("golden %s difere (tamanhos %d e %d)", name, len(out), len(want))
}

// assertShape verifica o invariante: N+2 linhas de 80 bytes, cada uma com \n.
func assertShape(t *testing.T, out []byte, n int) {
	t.Helper()
	if len(out) != (lineWidth+1)*(n+2) {
		t.Fatalf("tamanho = %d, quer %d", len(out), (lineWidth+1)*(n+2))
	}
	if !bytes.HasSuffix(out, []byte("\n")) {
		t.Fatal("arquivo não termina com \\n")
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != n+2 {
		t.Fatalf("linhas = %d, quer %d", len(lines), n+2)
	}
	for i, l := range lines {
		if len(l) != lineWidth {
			t.Errorf("linha %d tem %d bytes", i+1, len(l))
		}
	}
}

func lines(out []byte) []string {
	return strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
}

func TestEncode_ChallengeLine(t *testing.T) {
	out, err := Encode("GAR01", scheduleDate, fixedGeneratedAt, []domain.Trip{challengeTrip(t)})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	assertShape(t, out, 1)
	ls := lines(out)
	if ls[1] != challengeLine {
		t.Errorf("detalhe:\n      %s\ngot:  %q\nwant: %q", ruler, ls[1], challengeLine)
	}
	wantHeader := "1GAR01 2026120120261201140500" + strings.Repeat(" ", 51)
	if ls[0] != wantHeader {
		t.Errorf("header = %q, quer %q", ls[0], wantHeader)
	}
	wantFooter := "9000001000000000000" + strings.Repeat(" ", 61)
	if ls[2] != wantFooter {
		t.Errorf("rodapé = %q, quer %q", ls[2], wantFooter)
	}
}

func TestEncode_GoldenFull(t *testing.T) {
	trips := fullFixture(t)
	out, err := Encode("GAR01", scheduleDate, fixedGeneratedAt, trips)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	assertShape(t, out, len(trips))
	ls := lines(out)
	if ls[1] != challengeLine {
		t.Errorf("detalhe do enunciado:\n      %s\ngot:  %q\nwant: %q", ruler, ls[1], challengeLine)
	}
	wantFooter := "9000005000001000001" + strings.Repeat(" ", 61)
	if ls[len(ls)-1] != wantFooter {
		t.Errorf("rodapé = %q, quer %q", ls[len(ls)-1], wantFooter)
	}
	assertGolden(t, "export_gar01_20261201.golden", out)
}

func TestEncode_GoldenEmpty(t *testing.T) {
	out, err := Encode("GAR01", scheduleDate, fixedGeneratedAt, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	assertShape(t, out, 0)
	if len(out) != 162 {
		t.Errorf("tamanho = %d, quer 162", len(out))
	}
	wantFooter := "9000000000000000000" + strings.Repeat(" ", 61)
	if got := lines(out)[1]; got != wantFooter {
		t.Errorf("rodapé = %q, quer %q", got, wantFooter)
	}
	assertGolden(t, "export_empty.golden", out)
}

func TestEncode_GeneratedAtConvertedToUTC(t *testing.T) {
	gen := time.Date(2026, 12, 1, 21, 30, 0, 0, loc(t, "America/Manaus")) // 2026-12-02T01:30Z
	out, err := Encode("GAR01", scheduleDate, gen, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if got := lines(out)[0][15:29]; got != "20261202013000" {
		t.Errorf("geração = %q, quer 20261202013000", got)
	}
}

func TestEncode_CancelledWithAllocationIsC(t *testing.T) {
	tr := challengeTrip(t)
	tr.Status = "cancelled"
	out, err := Encode("GAR01", scheduleDate, fixedGeneratedAt, []domain.Trip{tr})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	ls := lines(out)
	if got := ls[1][69]; got != 'C' {
		t.Errorf("situação = %q, quer 'C'", got)
	}
	if got := ls[1][55:69]; got != "00000000      " {
		t.Errorf("motorista/veículo = %q, quer zeros e brancos", got)
	}
	wantFooter := "9000001000001000000" + strings.Repeat(" ", 61)
	if ls[2] != wantFooter {
		t.Errorf("rodapé = %q, quer %q", ls[2], wantFooter)
	}
}

func TestEncode_UnallocatedFields(t *testing.T) {
	tr := challengeTrip(t)
	tr.Allocation = nil
	out, err := Encode("GAR01", scheduleDate, fixedGeneratedAt, []domain.Trip{tr})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if got := lines(out)[1][55:70]; got != "00000000      P" {
		t.Errorf("matrícula/prefixo/situação = %q, quer %q", got, "00000000      P")
	}
}

func TestEncode_Errors(t *testing.T) {
	tests := []struct {
		name   string
		garage string
		mutate func(*domain.Trip)
	}{
		{"external_id com 13 chars", "GAR01", func(tr *domain.Trip) { tr.ExternalID = "V202612010011" }},
		{"line_code não ASCII", "GAR01", func(tr *domain.Trip) { tr.LineCode = "LÇ20" }},
		{"matrícula não numérica", "GAR01", func(tr *domain.Trip) { tr.Allocation.DriverRegistration = "12A45" }},
		{"garagem com 7 chars", "GARAGE1", func(*domain.Trip) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := challengeTrip(t)
			tt.mutate(&tr)
			out, err := Encode(tt.garage, scheduleDate, fixedGeneratedAt, []domain.Trip{tr})
			if err == nil {
				t.Fatal("esperava erro")
			}
			if out != nil {
				t.Errorf("com erro esperava nil, veio %d bytes", len(out))
			}
		})
	}
}

func TestEncode_TooManyTrips(t *testing.T) {
	trips := make([]domain.Trip, 1_000_000)
	for i := range trips {
		trips[i] = domain.Trip{ExternalID: fmt.Sprint(i), LineCode: "L", Origin: "AAA", Destination: "BBB", Status: "scheduled"}
	}
	out, err := Encode("GAR01", scheduleDate, fixedGeneratedAt, trips)
	if err == nil || out != nil {
		t.Fatalf("esperava nil e erro, veio %d bytes e %v", len(out), err)
	}
}
