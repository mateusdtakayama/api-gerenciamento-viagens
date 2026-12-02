package kernel

import (
	"strings"
	"testing"
)

func TestNewZones(t *testing.T) {
	z, err := NewZones(map[string]string{"CBA": "America/Cuiaba", "BSB": "America/Sao_Paulo", "GYN": "America/Sao_Paulo"})
	if err != nil {
		t.Fatalf("NewZones: %v", err)
	}
	loc, ok := z.Location("CBA")
	if !ok || loc.String() != "America/Cuiaba" {
		t.Errorf("Location(CBA) = %v, %v", loc, ok)
	}
	// Dois terminais no mesmo fuso.
	bsb, _ := z.Location("BSB")
	gyn, ok := z.Location("GYN")
	if !ok || gyn.String() != "America/Sao_Paulo" || bsb.String() != gyn.String() {
		t.Errorf("Location(GYN) = %v, %v; want America/Sao_Paulo", gyn, ok)
	}
	if _, ok := z.Location("XXX"); ok {
		t.Error("Location(XXX): ok = true, want false")
	}
}

// Sem terminais, não há fuso a validar.
func TestNewZones_Empty(t *testing.T) {
	z, err := NewZones(map[string]string{})
	if err != nil {
		t.Fatalf("NewZones: %v", err)
	}
	if _, ok := z.Location("BSB"); ok {
		t.Error("Location(BSB): ok = true, want false")
	}
}

// "" e "Local" carregam no Go (UTC e o fuso da máquina), mas não são o fuso
// do terminal. "UTC+3" o Postgres aceita e o Go não carrega.
func TestNewZones_Rejects(t *testing.T) {
	for _, tz := range []string{"", "Local", "UTC+3", "America/Nowhere"} {
		_, err := NewZones(map[string]string{"CBA": "America/Cuiaba", "ZZZ": tz})
		if err == nil || !strings.Contains(err.Error(), "terminal ZZZ") {
			t.Errorf("NewZones(ZZZ=%q): err = %v, want erro citando o terminal ZZZ", tz, err)
		}
	}
}
