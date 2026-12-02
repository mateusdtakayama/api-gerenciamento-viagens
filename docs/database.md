# Modelo de dados

Este documento mostra as tabelas do banco e as relações entre elas. A fonte da
verdade é a migration [00001_schema.sql](../migrations/00001_schema.sql). O `Scan` de
cada `store.go` e os tipos de teste em
[internal/platform/testdb](../internal/platform/testdb/fixtures.go) acompanham
esta migration ([ADR 0002](decisions/0002-stack.md)).

## Diagrama

```mermaid
erDiagram
    garages ||--o{ drivers : "tem"
    garages ||--o{ vehicles : "tem"
    garages ||--o{ trips : "opera"
    terminals ||--o{ trips : "origem (origin_code)"
    terminals ||--o{ trips : "destino (destination_code)"
    trips ||--o| trip_allocations : "alocada em"
    drivers ||--o{ trip_allocations : "dirige"
    vehicles ||--o{ trip_allocations : "é usado em"

    garages {
        text code PK "^[A-Z0-9]{1,6}$"
        text name
    }

    terminals {
        text code PK "^[A-Z]{3}$"
        text city
        text timezone "fuso que o Postgres reconhece"
    }

    drivers {
        text registration PK "^[0-9]{1,8}$"
        text name
        text garage_code FK
    }

    vehicles {
        text prefix PK "1 a 6 caracteres"
        text garage_code FK
    }

    trips {
        bigserial id PK
        text external_id UK "1 a 12 caracteres"
        text garage_code FK
        text line_code "1 a 6 caracteres"
        text origin_code FK
        text destination_code FK
        timestamptz departure "UTC"
        timestamptz arrival "UTC, maior que departure"
        date departure_local_date "data da partida no fuso da origem"
        text status "scheduled | cancelled"
        timestamptz source_updated_at "updated_at do legado"
        timestamptz created_at
        timestamptz updated_at
    }

    trip_allocations {
        bigint trip_id PK, FK
        text driver_registration FK
        text vehicle_prefix FK
        timestamptz departure FK "cópia de trips.departure"
        timestamptz arrival FK "cópia de trips.arrival"
        timestamptz allocated_at
    }
```

## Relações

| Tabela de origem | Coluna | Tabela de destino | Cardinalidade | Ação |
|------------------|--------|-------------------|---------------|------|
| `drivers` | `garage_code` | `garages.code` | N : 1 | Padrão (bloqueia a exclusão) |
| `vehicles` | `garage_code` | `garages.code` | N : 1 | Padrão |
| `trips` | `garage_code` | `garages.code` | N : 1 | Padrão |
| `trips` | `origin_code` | `terminals.code` | N : 1 | Padrão |
| `trips` | `destination_code` | `terminals.code` | N : 1 | Padrão |
| `trip_allocations` | `(trip_id, departure, arrival)` | `trips (id, departure, arrival)` | 0..1 : 1 | `ON UPDATE CASCADE`, `ON DELETE CASCADE` |
| `trip_allocations` | `driver_registration` | `drivers.registration` | N : 1 | Padrão |
| `trip_allocations` | `vehicle_prefix` | `vehicles.prefix` | N : 1 | Padrão |

### `trip_allocations`

- Uma viagem tem no máximo uma alocação, porque `trip_id` é a chave primária.
- A linha existe só enquanto a viagem está alocada. O cancelamento e a liberação
  apagam a linha. A viagem nunca é apagada.
- A tabela grava uma cópia de `departure` e `arrival`. A FK composta mantém a
  cópia igual à viagem:
  - O alvo da FK é a chave única `trips (id, departure, arrival)`.
  - Com `ON UPDATE CASCADE`, uma mudança de horário na viagem atualiza a cópia.
  - O sync apaga a alocação **antes** de mudar o horário
    ([ADR 0004](decisions/0004-sincronizacao-de-viagens.md)). Assim, o cascade
    nunca move um intervalo para dentro de uma exclusion constraint.
- Duas exclusion constraints (GiST, extensão `btree_gist`) impedem a sobreposição
  no banco, mesmo com concorrência:
  - `trip_allocations_driver_no_overlap`: o mesmo motorista com intervalos
    `tstzrange(departure, arrival, '[)')` que se sobrepõem.
  - `trip_allocations_vehicle_no_overlap`: a mesma regra para o veículo.
  - Os intervalos são semiabertos. Uma viagem que chega às 10:00 não se sobrepõe a
    uma viagem que parte às 10:00.

## Restrições e índices

| Tabela | Restrição ou índice | Regra |
|--------|---------------------|-------|
| `terminals` | `CHECK` em `timezone` | O Postgres deve reconhecer o fuso. |
| `trips` | `UNIQUE (external_id)` | A chave natural do legado. Impede viagens duplicadas no sync. |
| `trips` | `CHECK (arrival > departure)` | A chegada é depois da partida, em UTC. |
| `trips` | `CHECK` em `status` | Só `scheduled` ou `cancelled`. |
| `trips` | `UNIQUE (id, departure, arrival)` | Alvo da FK composta de `trip_allocations`. |
| `trips` | `trips_garage_local_date_idx (garage_code, departure_local_date)` | Índice da escala do dia e do export. |

## Regras que o banco não garante

O código da aplicação controla estas regras:

| Regra | Onde | Motivo |
|-------|------|--------|
| Descanso mínimo do motorista (`DRIVER_MIN_REST`) | `dispatch` (`domain.Check`), com lock no motorista | Uma exclusion constraint não controla uma distância mínima entre intervalos de forma simples ([ADR 0005](decisions/0005-alocacao-e-concorrencia.md)). |
| Motorista e veículo da mesma garagem da viagem | `dispatch` (`lockSameGarage`) | O schema não tem uma FK que relacione as três garagens. |
| Viagem cancelada não recebe alocação | `dispatch` (`Allocate`), com lock na viagem | Depende do `status` da viagem no momento da alocação. |
| Reativação pelo legado e liberação no cancelamento | `legacysync` (`domain.Decide`) | É uma regra de transição de estado, não de valor. |
| Alocação mantida no reagendamento só se ainda vale | `dispatch.Revalidate`, com lock no motorista e no veículo | Depende das outras alocações do motorista e do veículo, como na alocação. |
| `departure_local_date` correta | `legacysync` (`kernel.LocalDate` em `domain.Resolve`) | O valor depende do fuso do terminal de origem ([ADR 0003](decisions/0003-tempo-e-fusos.md)). |
| Fuso que o Go consegue carregar | Subida da API (`kernel.NewZones` em `cmd/api/main.go`): a API não sobe | O `CHECK` aceita fusos POSIX que o `time.LoadLocation` recusa ([ADR 0003](decisions/0003-tempo-e-fusos.md)). |

## Plano da consulta da escala

A escala e o export filtram por `garage_code` e `departure_local_date`, as
colunas de `trips_garage_local_date_idx`. O plano abaixo é a saída real do
`EXPLAIN` da consulta de `internal/schedule/store.go`, num banco com 20 mil
viagens em duas garagens e 365 dias, depois de um `ANALYZE`:

```
 Sort  (cost=86.18..86.24 rows=27 width=107)
   Sort Key: t.departure, t.external_id
   ->  Hash Left Join  (cost=4.58..85.53 rows=27 width=107)
         Hash Cond: (t.id = a.trip_id)
         ->  Bitmap Heap Scan on trips t  (cost=4.56..85.45 rows=27 width=51)
               Recheck Cond: ((garage_code = 'GAR01'::text) AND (departure_local_date = '2026-12-01'::date))
               ->  Bitmap Index Scan on trips_garage_local_date_idx  (cost=0.00..4.56 rows=27 width=0)
                     Index Cond: ((garage_code = 'GAR01'::text) AND (departure_local_date = '2026-12-01'::date))
         ->  Hash  (cost=0.00..0.00 rows=1 width=72)
               ->  Seq Scan on trip_allocations a  (cost=0.00..0.00 rows=1 width=72)
```

O índice entrega só as viagens do dia da garagem. A consulta não converte fuso,
porque a data local já está gravada. O `Seq Scan` em `trip_allocations`
aparece porque a tabela está vazia nesse teste.
