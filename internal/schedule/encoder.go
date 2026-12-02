package schedule

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"mplan/internal/kernel"
	"mplan/internal/schedule/domain"
)

const lineWidth = 80

// Encode nunca trunca: campo que não cabe ou não é ASCII imprimível é erro e
// nenhum byte do arquivo é devolvido.
func Encode(garageCode string, date, generatedAt time.Time, trips []domain.Trip) ([]byte, error) {
	// Checa o total antes de montar: N > 999999 não cabe no rodapé.
	total, err := num("detail_count", len(trips), 6)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	buf.Grow((lineWidth + 1) * (len(trips) + 2))

	garage, err := alpha("garage_code", garageCode, 6)
	if err != nil {
		return nil, err
	}
	header := "1" + garage + date.Format("20060102") + generatedAt.UTC().Format("20060102150405") + strings.Repeat(" ", 51)
	if err := writeLine(&buf, "header", header); err != nil {
		return nil, err
	}

	var cancelled, pending int
	for i, t := range trips {
		line, err := detail(i+1, t)
		if err != nil {
			return nil, fmt.Errorf("schedule: trip %d: %w", i+1, err)
		}
		if err := writeLine(&buf, "detail", line); err != nil {
			return nil, err
		}
		switch t.Situation() {
		case kernel.SituationCancelled:
			cancelled++
		case kernel.SituationPending:
			pending++
		}
	}

	c, err := num("cancelled_count", cancelled, 6)
	if err != nil {
		return nil, err
	}
	p, err := num("pending_count", pending, 6)
	if err != nil {
		return nil, err
	}
	if err := writeLine(&buf, "footer", "9"+total+c+p+strings.Repeat(" ", 61)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func detail(seq int, t domain.Trip) (string, error) {
	// Só A imprime motorista e veículo: C tem precedência e sai sem alocação.
	situation := t.Situation()
	driver, prefix := "0", ""
	if situation == kernel.SituationAllocated {
		driver, prefix = t.Allocation.DriverRegistration, t.Allocation.VehiclePrefix
	}
	var b strings.Builder
	var err error
	add := func(v string, e error) {
		if err == nil {
			err = e
			b.WriteString(v)
		}
	}
	b.WriteByte('2')
	add(num("sequence", seq, 6))
	add(alpha("external_id", t.ExternalID, 12))
	add(alpha("line_code", t.LineCode, 6))
	add(alpha("origin", t.Origin, 3))
	add(alpha("destination", t.Destination, 3))
	add(numStr("departure", t.Departure.Format("200601021504"), 12))
	add(numStr("arrival", t.Arrival.Format("200601021504"), 12))
	add(numStr("driver_registration", driver, 8))
	add(alpha("vehicle_prefix", prefix, 6))
	if err != nil {
		return "", err
	}
	b.WriteByte(byte(situation))
	b.WriteString(strings.Repeat(" ", 10))
	return b.String(), nil
}

func writeLine(buf *bytes.Buffer, kind, line string) error {
	if len(line) != lineWidth {
		return fmt.Errorf("schedule: %s line has %d bytes, want %d", kind, len(line), lineWidth)
	}
	buf.WriteString(line)
	buf.WriteByte('\n')
	return nil
}
