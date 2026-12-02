-- +goose Up
-- Schema inicial do serviço de escala.
-- Instantes são sempre timestamptz (UTC); o fuso local vem do terminal.

CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE garages (
    code text PRIMARY KEY CHECK (code ~ '^[A-Z0-9]{1,6}$'),
    name text NOT NULL
);

CREATE TABLE terminals (
    code     text PRIMARY KEY CHECK (code ~ '^[A-Z]{3}$'),
    city     text NOT NULL,
    timezone text NOT NULL
        -- Fuso desconhecido faz a expressão falhar e o INSERT é rejeitado.
        CHECK ((TIMESTAMPTZ '2000-01-01 00:00:00+00' AT TIME ZONE timezone) IS NOT NULL)
);

CREATE TABLE drivers (
    registration text PRIMARY KEY CHECK (registration ~ '^[0-9]{1,8}$'),
    name         text NOT NULL,
    garage_code  text NOT NULL REFERENCES garages (code)
);

CREATE TABLE vehicles (
    prefix      text PRIMARY KEY CHECK (char_length(prefix) BETWEEN 1 AND 6),
    garage_code text NOT NULL REFERENCES garages (code)
);

CREATE TABLE trips (
    id                   bigserial PRIMARY KEY,
    external_id          text        NOT NULL UNIQUE CHECK (char_length(external_id) BETWEEN 1 AND 12),
    garage_code          text        NOT NULL REFERENCES garages (code),
    line_code            text        NOT NULL CHECK (char_length(line_code) BETWEEN 1 AND 6),
    origin_code          text        NOT NULL REFERENCES terminals (code),
    destination_code     text        NOT NULL REFERENCES terminals (code),
    departure            timestamptz NOT NULL,
    arrival              timestamptz NOT NULL,
    -- Data da partida no fuso do terminal de origem (base da escala do dia).
    departure_local_date date        NOT NULL,
    status               text        NOT NULL CHECK (status IN ('scheduled', 'cancelled')),
    -- updated_at enviado pelo legado: controla a ordem das versões.
    source_updated_at    timestamptz NOT NULL,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CHECK (arrival > departure),
    -- Alvo da FK composta de trip_allocations (mantém o intervalo em sincronia).
    UNIQUE (id, departure, arrival)
);

CREATE INDEX trips_garage_local_date_idx ON trips (garage_code, departure_local_date);

-- Uma linha por viagem alocada. Cancelar ou desalocar = apagar a linha.
-- O intervalo é desnormalizado para que as exclusion constraints impeçam,
-- no próprio banco, sobreposição de motorista e de veículo mesmo sob concorrência.
CREATE TABLE trip_allocations (
    trip_id             bigint      PRIMARY KEY,
    driver_registration text        NOT NULL REFERENCES drivers (registration),
    vehicle_prefix      text        NOT NULL REFERENCES vehicles (prefix),
    departure           timestamptz NOT NULL,
    arrival             timestamptz NOT NULL,
    allocated_at        timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (trip_id, departure, arrival)
        REFERENCES trips (id, departure, arrival)
        ON UPDATE CASCADE ON DELETE CASCADE,
    CONSTRAINT trip_allocations_driver_no_overlap
        EXCLUDE USING gist (driver_registration WITH =, tstzrange(departure, arrival, '[)') WITH &&),
    CONSTRAINT trip_allocations_vehicle_no_overlap
        EXCLUDE USING gist (vehicle_prefix WITH =, tstzrange(departure, arrival, '[)') WITH &&)
);

-- +goose Down
DROP TABLE trip_allocations;
DROP TABLE trips;
DROP TABLE vehicles;
DROP TABLE drivers;
DROP TABLE terminals;
DROP TABLE garages;
DROP EXTENSION IF EXISTS btree_gist;
