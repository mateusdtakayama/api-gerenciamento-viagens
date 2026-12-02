package schedule

import (
	"bytes"
	"testing"
	"time"

	"mplan/internal/kernel"
	"mplan/internal/schedule/domain"
)

// FuzzEncode: nunca dá panic; sem erro, o arquivo tem cabeçalho, uma linha
// por viagem e rodapé, e toda linha tem 80 bytes mais \n. Com erro, nenhum
// byte. O make test roda só o corpus semente; para gerar entradas:
// go test -fuzz=FuzzEncode -fuzztime=30s ./internal/schedule
func FuzzEncode(f *testing.F) {
	// Valores do exemplo do enunciado (os horários vão em UTC: 00:00 e 14:00 de 02/12/2026).
	f.Add("GAR01", "V20261201001", "L1020", "CBA", "GYN", "12345", "40512",
		int64(1796169600), int64(1796220000), true, false, uint8(2))
	f.Add("GAR01", "V20261201002", "L1Ç20", "BSB", "MAO", "", "", int64(0), int64(0), false, false, uint8(1))
	f.Add("GARAGE7", "V2026120100123", "L10200", "CBAX", "GY", "123456789", "4051234", int64(-1), int64(1<<40), true, true, uint8(3))
	f.Add("", "", "", "", "", "0", "", int64(253402300800), int64(0), true, true, uint8(0))

	f.Fuzz(func(t *testing.T, garage, externalID, line, origin, dest, driver, vehicle string,
		dep, arr int64, allocated, cancelled bool, n uint8) {
		trip := domain.Trip{
			ExternalID: externalID, LineCode: line, Origin: origin, Destination: dest,
			Departure: time.Unix(dep, 0).UTC(), Arrival: time.Unix(arr, 0).UTC(),
			Status: kernel.StatusScheduled,
		}
		if cancelled {
			trip.Status = kernel.StatusCancelled
		}
		if allocated {
			trip.Allocation = &domain.Allocation{DriverRegistration: driver, VehiclePrefix: vehicle}
		}
		trips := make([]domain.Trip, int(n)%4)
		for i := range trips {
			trips[i] = trip
		}
		date := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		body, err := Encode(garage, date, date.Add(14*time.Hour), trips)
		if err != nil {
			if body != nil {
				t.Fatalf("Encode devolveu erro (%v) e %d bytes", err, len(body))
			}
			return
		}
		lines := bytes.SplitAfter(body, []byte("\n"))
		if last := lines[len(lines)-1]; len(last) != 0 {
			t.Fatalf("o arquivo não termina em \\n: %q", last)
		}
		lines = lines[:len(lines)-1]
		if len(lines) != len(trips)+2 {
			t.Fatalf("linhas = %d, want %d", len(lines), len(trips)+2)
		}
		for i, l := range lines {
			if len(l) != lineWidth+1 {
				t.Fatalf("linha %d tem %d bytes, want %d: %q", i, len(l), lineWidth+1, l)
			}
		}
	})
}
