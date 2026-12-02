# ADR 0002 — Stack técnica

- **Status:** aceita
- **Data:** 2026-12-01

## Contexto

O desafio exige Go 1.22+ e PostgreSQL 15+ e deixa as bibliotecas livres. O
projeto deve subir com `docker compose up` e ter testes automatizados.

## Decisão

| Tema         | Escolha | Motivo |
|--------------|---------|--------|
| Linguagem    | **Go 1.26** (toolchain `go1.26.11` no `go.mod`) | Atende "1.22+". O `net/http` já roteia por método e path params. A versão de patch fixa tira as vulnerabilidades da biblioteca padrão que o `govulncheck` aponta. |
| HTTP         | **`net/http` da stdlib** | `ServeMux` com `POST /trips/{id}/allocate` dispensa framework. |
| Banco (acesso) | **pgx** (`pgxpool`) com SQL escrito à mão | Os locks, o upsert (`ON CONFLICT … RETURNING`) e as consultas de conflito ficam visíveis no código. Erros do Postgres são inspecionados como `*pgconn.PgError`. |
| Migrations   | **goose, SQL puro, embutido via `embed.FS`**, executado no startup | Ver a seção abaixo. |
| Seed         | Migration própria do goose | O dado de exemplo fica versionado junto com o schema. |
| Banco        | **PostgreSQL 16** | Atende "15+". Usa `btree_gist` para exclusion constraints. |
| Testes       | `testing` + **testcontainers-go** | Os testes de integração rodam contra um Postgres real, sem mocks de SQL. |
| Logs         | `log/slog` | Stdlib e estruturado. |
| Container    | Dockerfile multi-stage (`golang:1.26.11-alpine` → `distroless/static`) + `docker-compose.yml` com Postgres e healthcheck do banco e da API | Imagem final pequena; `docker compose up` sobe tudo. |

### Acesso ao banco com pgx

- **`pgxpool`** é a única forma de acesso ao banco. `db.Open` cria o pool (20
  conexões, vida de 30 min, ociosa por 5 min) e pinga até o contexto expirar.
- **Transações com `db.WithTx`.** A função usa `pgx.BeginTxFunc`, que faz
  rollback se o callback devolve erro e commit se não devolve. Ela pede READ
  COMMITTED de forma explícita e repete a transação em deadlock ou falha de
  serialização ([ADR 0005](0005-alocacao-e-concorrencia.md)).
- **Leitura explícita.** `QueryRow(...).Scan(...)` com `pgx.ErrNoRows` para "não
  existe"; `pgx.CollectRows` e `pgx.ForEachRow` para listas. No sync,
  `INSERT … ON CONFLICT DO NOTHING RETURNING id` sem linha devolve
  `pgx.ErrNoRows`, que significa "outra transação inseriu antes".
- **Fixtures de teste em SQL** (`testdb.InsertTrip`, `InsertAllocation`,
  `LoadTrip`, `TerminalLocation`, `Zones`, `Exec`), com os tipos `testdb.Trip`
  e `testdb.Allocation`.

### Migrations com goose

- O schema fica explícito em `.sql` versionado e revisável. O desafio pede
  *migrations* como entregável.
- O SQL puro permite `CREATE EXTENSION btree_gist` e `EXCLUDE USING gist (...)`,
  que são a rede de segurança contra alocação sobreposta sob concorrência.
- O goose exige `*sql.DB`; ele recebe `stdlib.OpenDBFromPool(pool)`. Fechar esse
  `*sql.DB` não fecha o pool.

**Regra:** só o goose altera o schema.

## Alternativas consideradas

- **Um ORM (GORM).** As escritas importantes usam lock e SQL específico do
  Postgres. Um ORM seria uma camada a mais entre o código e o SQL, e o
  `AutoMigrate` não versiona nem cria exclusion constraints.
- **`database/sql` com o driver `pgx/stdlib`.** Exige `sql.Null*` e conversões a
  mais, e perde a API do pgx (`CollectRows`, `BeginTxFunc`, `ErrNoRows` tipado).
- **sqlc** (gerar Go a partir do SQL). Bom para muitas consultas. Aqui são
  poucas, e um gerador a mais no build não se paga.

## Consequências

- O mapeamento coluna → campo fica escrito no `Scan`. Uma coluna nova exige
  mudar o `SELECT` e o `Scan`, e o teste de integração do caso de uso acusa o
  erro.
- O goose ainda precisa de `database/sql`, só na migração.
- Rodar a suíte completa exige Docker disponível.
