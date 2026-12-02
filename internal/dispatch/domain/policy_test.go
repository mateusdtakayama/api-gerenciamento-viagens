package domain

import (
	"slices"
	"testing"
	"time"
)

var base = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time { return base.Add(d) }

func iv(id string, dep, arr time.Duration) Booking {
	return Booking{ExternalID: id, Departure: at(dep), Arrival: at(arr)}
}

const (
	h       = time.Hour
	m       = time.Minute
	ns      = time.Nanosecond
	minRest = 8 * time.Hour
)

// candidate ocupa [10:00, 14:00) UTC.
var candidate = iv("CAND", 0, 4*h)

func TestCheck(t *testing.T) {
	tests := []struct {
		name    string
		driver  []Booking
		vehicle []Booking
		minRest time.Duration
		want    []Conflict // nil = alocação válida
	}{
		{"listas vazias", nil, nil, minRest, nil},
		{"listas vazias não nulas", []Booking{}, []Booking{}, minRest, nil},

		// Sobreposição do motorista.
		{"motorista contida", []Booking{iv("A", 1*h, 3*h)}, nil, minRest, []Conflict{{ErrDriverOverlap, "A"}}},
		{"motorista que contém", []Booking{iv("A", -1*h, 5*h)}, nil, minRest, []Conflict{{ErrDriverOverlap, "A"}}},
		{"motorista parcial à esquerda", []Booking{iv("A", -2*h, 1*h)}, nil, minRest, []Conflict{{ErrDriverOverlap, "A"}}},
		{"motorista parcial à direita", []Booking{iv("A", 3*h, 6*h)}, nil, minRest, []Conflict{{ErrDriverOverlap, "A"}}},
		{"motorista idêntica", []Booking{iv("A", 0, 4*h)}, nil, minRest, []Conflict{{ErrDriverOverlap, "A"}}},
		{"motorista sobreposta por 1min com minRest 0", []Booking{iv("A", -2*h, 1*m)}, nil, 0, []Conflict{{ErrDriverOverlap, "A"}}},

		// Encostadas não sobrepõem; para o motorista só passam com minRest 0.
		{"motorista encostada antes com minRest 0", []Booking{iv("A", -4*h, 0)}, nil, 0, nil},
		{"motorista encostada depois com minRest 0", []Booking{iv("A", 4*h, 8*h)}, nil, 0, nil},
		{"motorista encostada antes com minRest 8h", []Booking{iv("A", -4*h, 0)}, nil, minRest, []Conflict{{ErrDriverRest, "A"}}},
		{"motorista encostada depois com minRest 8h", []Booking{iv("A", 4*h, 8*h)}, nil, minRest, []Conflict{{ErrDriverRest, "A"}}},

		// Descanso nos dois lados.
		{"descanso antes de 7h59", []Booking{iv("A", -12*h, -(7*h + 59*m))}, nil, minRest, []Conflict{{ErrDriverRest, "A"}}},
		{"descanso antes de 8h", []Booking{iv("A", -12*h, -8*h)}, nil, minRest, nil},
		{"descanso antes de 8h01", []Booking{iv("A", -12*h, -(8*h + 1*m))}, nil, minRest, nil},
		{"descanso depois de 7h59", []Booking{iv("A", 4*h+7*h+59*m, 20*h)}, nil, minRest, []Conflict{{ErrDriverRest, "A"}}},
		{"descanso depois de 8h", []Booking{iv("A", 12*h, 20*h)}, nil, minRest, nil},
		{"descanso depois de 8h01", []Booking{iv("A", 12*h+1*m, 20*h)}, nil, minRest, nil},

		// Veículo só tem sobreposição.
		{"veículo encostado antes", nil, []Booking{iv("V", -4*h, 0)}, minRest, nil},
		{"veículo encostado depois", nil, []Booking{iv("V", 4*h, 8*h)}, minRest, nil},
		{"veículo com 1min de folga antes", nil, []Booking{iv("V", -4*h, -1*m)}, minRest, nil},
		{"veículo com 1min de folga depois", nil, []Booking{iv("V", 4*h+1*m, 8*h)}, minRest, nil},
		{"veículo sobreposto", nil, []Booking{iv("V", 3*h, 6*h)}, minRest, []Conflict{{ErrVehicleOverlap, "V"}}},

		// Fronteira de 1ns: a regra compara instantes exatos, sem arredondar.
		{"descanso antes de 8h menos 1ns", []Booking{iv("A", -12*h, -(8*h - ns))}, nil, minRest, []Conflict{{ErrDriverRest, "A"}}},
		{"descanso depois de 8h menos 1ns", []Booking{iv("A", 12*h-ns, 20*h)}, nil, minRest, []Conflict{{ErrDriverRest, "A"}}},
		{"motorista sobreposta por 1ns antes", []Booking{iv("A", -4*h, ns)}, nil, 0, []Conflict{{ErrDriverOverlap, "A"}}},
		{"motorista sobreposta por 1ns depois", []Booking{iv("A", 4*h-ns, 8*h)}, nil, 0, []Conflict{{ErrDriverOverlap, "A"}}},
		{"veículo sobreposto por 1ns antes", nil, []Booking{iv("V", -4*h, ns)}, minRest, []Conflict{{ErrVehicleOverlap, "V"}}},
		{"veículo sobreposto por 1ns depois", nil, []Booking{iv("V", 4*h-ns, 8*h)}, minRest, []Conflict{{ErrVehicleOverlap, "V"}}},
		{"veículo idêntico", nil, []Booking{iv("V", 0, 4*h)}, minRest, []Conflict{{ErrVehicleOverlap, "V"}}},

		// Todas as violações, na ordem: sobreposição do motorista → descanso do
		// motorista → sobreposição do veículo; dentro de cada regra, partida
		// mais cedo.
		{
			"sobreposição do motorista antes do descanso anterior",
			[]Booking{iv("R", -6*h, -1*h), iv("O", 3*h, 6*h)}, nil, minRest,
			[]Conflict{{ErrDriverOverlap, "O"}, {ErrDriverRest, "R"}},
		},
		{
			"descanso do motorista antes da sobreposição do veículo",
			[]Booking{iv("R", 5*h, 6*h)}, []Booking{iv("V", 1*h, 2*h)}, minRest,
			[]Conflict{{ErrDriverRest, "R"}, {ErrVehicleOverlap, "V"}},
		},
		{
			"sobreposição do motorista antes da sobreposição do veículo",
			[]Booking{iv("O", 1*h, 2*h)}, []Booking{iv("V", -1*h, 1*h)}, minRest,
			[]Conflict{{ErrDriverOverlap, "O"}, {ErrVehicleOverlap, "V"}},
		},
		{
			"duas sobreposições do motorista: partida mais cedo, fora de ordem no slice",
			[]Booking{iv("B", 2*h, 5*h), iv("A", -1*h, 1*h)}, nil, minRest,
			[]Conflict{{ErrDriverOverlap, "A"}, {ErrDriverOverlap, "B"}},
		},
		{
			"duas violações de descanso: partida mais cedo, fora de ordem no slice",
			[]Booking{iv("D", 6*h, 7*h), iv("C", -3*h, -2*h)}, nil, minRest,
			[]Conflict{{ErrDriverRest, "C"}, {ErrDriverRest, "D"}},
		},
		{
			"duas sobreposições do veículo: partida mais cedo, fora de ordem no slice",
			nil, []Booking{iv("W", 3*h, 5*h), iv("V", 1*h, 2*h)}, minRest,
			[]Conflict{{ErrVehicleOverlap, "V"}, {ErrVehicleOverlap, "W"}},
		},
		{
			"mesma partida: desempate pelo ExternalID",
			[]Booking{iv("Z", 1*h, 2*h), iv("M", 1*h, 3*h)}, nil, minRest,
			[]Conflict{{ErrDriverOverlap, "M"}, {ErrDriverOverlap, "Z"}},
		},
		{
			"a mesma viagem conflita com o motorista e com o veículo",
			[]Booking{iv("X", 1*h, 2*h)}, []Booking{iv("X", 1*h, 2*h)}, minRest,
			[]Conflict{{ErrDriverOverlap, "X"}, {ErrVehicleOverlap, "X"}},
		},
		{
			"as três regras com várias viagens fora de ordem",
			[]Booking{iv("R2", 6*h, 7*h), iv("O2", 2*h, 5*h), iv("R1", -3*h, -2*h), iv("O1", -1*h, 1*h), iv("OK", 13*h, 14*h)},
			[]Booking{iv("V2", 3*h, 5*h), iv("VOK", 4*h, 5*h), iv("V1", -1*h, 1*h)}, minRest,
			[]Conflict{
				{ErrDriverOverlap, "O1"}, {ErrDriverOverlap, "O2"},
				{ErrDriverRest, "R1"}, {ErrDriverRest, "R2"},
				{ErrVehicleOverlap, "V1"}, {ErrVehicleOverlap, "V2"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertConflicts(t, Check(candidate, tt.driver, tt.vehicle, tt.minRest), tt.want)
		})
	}
}

func TestCheckComparaInstantes(t *testing.T) {
	cuiaba, err := time.LoadLocation("America/Cuiaba") // UTC-4
	if err != nil {
		t.Fatal(err)
	}
	saoPaulo, err := time.LoadLocation("America/Sao_Paulo") // UTC-3
	if err != nil {
		t.Fatal(err)
	}
	local := func(loc *time.Location, hour, minute int) time.Time {
		return time.Date(2026, 12, 1, hour, minute, 0, 0, loc)
	}

	t.Run("parede sobrepõe, instante não", func(t *testing.T) {
		// Candidata 10:00–12:00 em Cuiabá = 14:00–16:00 UTC.
		cand := Booking{ExternalID: "CAND", Departure: local(cuiaba, 10, 0), Arrival: local(cuiaba, 12, 0)}
		// Existente 08:00–10:30 em São Paulo = 11:00–13:30 UTC.
		prev := Booking{ExternalID: "A", Departure: local(saoPaulo, 8, 0), Arrival: local(saoPaulo, 10, 30)}
		assertConflicts(t, Check(cand, []Booking{prev}, []Booking{prev}, 0), nil)
	})

	t.Run("parede não sobrepõe, instante sim", func(t *testing.T) {
		// Candidata 09:00–10:30 em Cuiabá = 13:00–14:30 UTC.
		cand := Booking{ExternalID: "CAND", Departure: local(cuiaba, 9, 0), Arrival: local(cuiaba, 10, 30)}
		// Existente 11:00–12:30 em São Paulo = 14:00–15:30 UTC.
		next := Booking{ExternalID: "A", Departure: local(saoPaulo, 11, 0), Arrival: local(saoPaulo, 12, 30)}
		assertConflicts(t, Check(cand, []Booking{next}, nil, 0), []Conflict{{ErrDriverOverlap, "A"}})
		assertConflicts(t, Check(cand, nil, []Booking{next}, 0), []Conflict{{ErrVehicleOverlap, "A"}})
	})

	t.Run("descanso calculado em UTC", func(t *testing.T) {
		// Existente chega 06:00 em São Paulo = 09:00 UTC; candidata parte
		// 13:00 em Cuiabá = 17:00 UTC. Descanso real de 8h (parede sugere 7h).
		prev := Booking{ExternalID: "A", Departure: local(saoPaulo, 1, 0), Arrival: local(saoPaulo, 6, 0)}
		cand := Booking{ExternalID: "CAND", Departure: local(cuiaba, 13, 0), Arrival: local(cuiaba, 15, 0)}
		assertConflicts(t, Check(cand, []Booking{prev}, nil, minRest), nil)
		assertConflicts(t, Check(cand, []Booking{prev}, nil, minRest+time.Minute), []Conflict{{ErrDriverRest, "A"}})
	})
}

func TestCheckNaoAlteraEntrada(t *testing.T) {
	driver := []Booking{iv("B", 2*h, 5*h), iv("A", -1*h, 1*h), iv("C", 6*h, 7*h)}
	vehicle := []Booking{iv("W", 3*h, 5*h), iv("V", 1*h, 2*h)}
	driverCopy := slices.Clone(driver)
	vehicleCopy := slices.Clone(vehicle)

	Check(candidate, driver, vehicle, minRest)

	if !slices.Equal(driver, driverCopy) {
		t.Errorf("driverTrips alterado: %v, antes %v", driver, driverCopy)
	}
	if !slices.Equal(vehicle, vehicleCopy) {
		t.Errorf("vehicleTrips alterado: %v, antes %v", vehicle, vehicleCopy)
	}
}

func assertConflicts(t *testing.T, got, want []Conflict) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("Check() = %v, want %v", got, want)
	}
}
