package db_test

import (
	"context"
	"testing"

	"mplan/internal/platform/testdb"
)

func TestSeedTerminalsMatchChallengeTable(t *testing.T) {
	g := testdb.Pool(t)
	want := map[string][2]string{
		"BSB": {"Brasília", "America/Sao_Paulo"},
		"GYN": {"Goiânia", "America/Sao_Paulo"},
		"FOR": {"Fortaleza", "America/Fortaleza"},
		"CBA": {"Cuiabá", "America/Cuiaba"},
		"PVH": {"Porto Velho", "America/Porto_Velho"},
		"MAO": {"Manaus", "America/Manaus"},
	}

	for code, w := range want {
		var row struct{ City, Timezone string }
		if err := g.QueryRow(context.Background(), `SELECT city, timezone FROM terminals WHERE code = $1`, code).Scan(&row.City, &row.Timezone); err != nil {
			t.Fatal(err)
		}
		if row.City != w[0] || row.Timezone != w[1] {
			t.Errorf("%s = %+v, want city=%s tz=%s", code, row, w[0], w[1])
		}
	}
}

func TestSeedGaragesHaveDriversAndVehicles(t *testing.T) {
	g := testdb.Pool(t)

	for _, garage := range []string{"GAR01", "GAR02"} {
		var drivers, vehicles int64
		ctx := context.Background()
		if err := g.QueryRow(ctx, `SELECT count(*) FROM drivers WHERE garage_code = $1`, garage).Scan(&drivers); err != nil {
			t.Fatal(err)
		}
		if err := g.QueryRow(ctx, `SELECT count(*) FROM vehicles WHERE garage_code = $1`, garage).Scan(&vehicles); err != nil {
			t.Fatal(err)
		}
		if drivers < 1 || vehicles < 1 {
			t.Errorf("%s: drivers=%d vehicles=%d, want >= 1 each", garage, drivers, vehicles)
		}
	}
}

func TestSeedContainsChallengeExampleResources(t *testing.T) {
	g := testdb.Pool(t)

	var driverGarage, vehicleGarage string
	ctx := context.Background()
	if err := g.QueryRow(ctx, `SELECT garage_code FROM drivers WHERE registration = '12345'`).Scan(&driverGarage); err != nil {
		t.Fatal(err)
	}
	if err := g.QueryRow(ctx, `SELECT garage_code FROM vehicles WHERE prefix = '40512'`).Scan(&vehicleGarage); err != nil {
		t.Fatal(err)
	}

	if driverGarage != "GAR01" || vehicleGarage != "GAR01" {
		t.Fatalf("driver 12345 garage=%q, vehicle 40512 garage=%q, want GAR01", driverGarage, vehicleGarage)
	}
}
