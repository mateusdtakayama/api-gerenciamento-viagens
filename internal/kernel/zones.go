package kernel

import (
	"fmt"
	"time"
)

// Zones liga o código de cada terminal ao seu fuso já carregado. A API monta
// um Zones na subida e o usa em toda conversão de horário.
type Zones struct {
	byCode map[string]*time.Location
}

// NewZones carrega o fuso de cada terminal. Um fuso que o Go não carrega é
// erro, nunca um horário no fuso errado. "" e "Local" também são erro: o
// time.LoadLocation aceita os dois, mas eles dão UTC e o fuso da máquina, não
// o do terminal.
func NewZones(tzByCode map[string]string) (Zones, error) {
	z := Zones{byCode: make(map[string]*time.Location, len(tzByCode))}
	for code, tz := range tzByCode {
		if tz == "" || tz == "Local" {
			return Zones{}, fmt.Errorf("terminal %s: timezone %q is not an IANA zone name", code, tz)
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return Zones{}, fmt.Errorf("terminal %s: %w", code, err)
		}
		z.byCode[code] = loc
	}
	return z, nil
}

// Location devolve ok = false para um terminal desconhecido.
func (z Zones) Location(code string) (*time.Location, bool) {
	loc, ok := z.byCode[code]
	return loc, ok
}
