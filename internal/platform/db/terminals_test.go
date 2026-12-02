package db_test

import (
	"context"
	"testing"

	"mplan/internal/platform/db"
	"mplan/internal/platform/testdb"
)

func TestTerminalZones_Seed(t *testing.T) {
	g := testdb.Pool(t)
	got, err := db.TerminalZones(context.Background(), g)
	if err != nil {
		t.Fatalf("TerminalZones: %v", err)
	}
	want := map[string]string{
		"BSB": "America/Sao_Paulo",
		"GYN": "America/Sao_Paulo",
		"FOR": "America/Fortaleza",
		"CBA": "America/Cuiaba",
		"PVH": "America/Porto_Velho",
		"MAO": "America/Manaus",
	}
	// Outros testes do pacote gravam terminais próprios: o seed precisa estar
	// lá, e o total precisa bater com a tabela.
	for code, tz := range want {
		if got[code] != tz {
			t.Errorf("TerminalZones[%s] = %q, want %q", code, got[code], tz)
		}
	}
	var total int
	if err := g.QueryRow(context.Background(), `SELECT count(*) FROM terminals`).Scan(&total); err != nil {
		t.Fatalf("count: %v", err)
	}
	if len(got) != total {
		t.Errorf("TerminalZones tem %d terminais, a tabela tem %d", len(got), total)
	}
}
