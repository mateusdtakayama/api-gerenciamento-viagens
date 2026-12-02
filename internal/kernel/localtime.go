package kernel

import (
	"errors"
	"fmt"
	"time"
)

const localLayout = "2006-01-02T15:04:05"

var (
	ErrLocalTimeFormat = errors.New("kernel: invalid local time format")
	// ErrNonexistentLocalTime indica horário pulado no início do horário de verão.
	ErrNonexistentLocalTime = errors.New("kernel: nonexistent local time")
	// ErrAmbiguousLocalTime indica horário que ocorre duas vezes no fim do horário de verão.
	ErrAmbiguousLocalTime = errors.New("kernel: ambiguous local time")
)

// ToUTC converte o horário de parede de um terminal ("AAAA-MM-DDThh:mm:ss",
// sem offset) para UTC. Recusa outro formato e os horários inexistentes ou
// ambíguos do horário de verão: o serviço nunca escolhe um offset sozinho.
func ToUTC(local string, loc *time.Location) (time.Time, error) {
	wall, err := time.Parse(localLayout, local)
	// time.Parse aceita fração de segundo mesmo fora do layout; reformatar garante o formato exato.
	if err != nil || wall.Format(localLayout) != local {
		return time.Time{}, fmt.Errorf("%w: %q", ErrLocalTimeFormat, local)
	}

	y, mo, d := wall.Date()
	h, mi, s := wall.Clock()
	t := time.Date(y, mo, d, h, mi, s, 0, loc)

	// No salto do horário de verão, time.Date normaliza para outro horário de parede.
	if !sameWall(t.In(loc), wall) {
		return time.Time{}, fmt.Errorf("%w: %q em %s", ErrNonexistentLocalTime, local, loc)
	}

	// Ambíguo: o mesmo horário de parede também existe sob outro offset vigente nas redondezas.
	_, off := t.Zone()
	for _, probe := range []time.Time{t.Add(-12 * time.Hour), t.Add(12 * time.Hour)} {
		_, other := probe.In(loc).Zone()
		if other == off {
			continue
		}
		alt := t.Add(time.Duration(off-other) * time.Second)
		if sameWall(alt.In(loc), wall) {
			return time.Time{}, fmt.Errorf("%w: %q em %s", ErrAmbiguousLocalTime, local, loc)
		}
	}

	return t.UTC(), nil
}

// LocalDate devolve a data como meia-noite em UTC; o fuso só carrega a data.
func LocalDate(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func sameWall(a, b time.Time) bool {
	ay, amo, ad := a.Date()
	ah, ami, as := a.Clock()
	by, bmo, bd := b.Date()
	bh, bmi, bs := b.Clock()
	return ay == by && amo == bmo && ad == bd && ah == bh && ami == bmi && as == bs
}
