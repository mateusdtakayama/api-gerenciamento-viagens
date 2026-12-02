# API de escala de viagens

Este repositório é a minha solução para o desafio técnico do processo seletivo da
mplan (desenvolvedor pleno). O desafio pede um serviço em Go que:

- Recebe as viagens do sistema legado.
- Aloca um motorista e um veículo a cada viagem.
- Cancela viagens.
- Publica a escala do dia em JSON e em um arquivo de largura fixa.

As regras de alocação controlam a sobreposição de horários e o descanso mínimo do
motorista. As regras continuam válidas quando dois despachantes alocam ao mesmo
tempo.

**Stack:** Go 1.26, `net/http`, PostgreSQL 16, pgx, goose e testcontainers. Todas
as consultas são SQL escrito à mão, executado pelo pgx. O goose aplica as
migrations, que são escritas em SQL puro.

## Índice

- [Como iniciar o serviço](#como-iniciar-o-serviço)
  - [Dados do seed](#dados-do-seed)
- [Como executar os testes](#como-executar-os-testes)
  - [Cobertura](#cobertura)
  - [Testes principais](#testes-principais)
- [Exemplos de uso](#exemplos-de-uso)
  - [1. Sincronizar viagens — `POST /sync/trips`](#1-sincronizar-viagens--post-synctrips)
  - [2. Alocar motorista e veículo — `POST /trips/{id}/allocate`](#2-alocar-motorista-e-veículo--post-tripsidallocate)
  - [3. Escala do dia — `GET /garages/{code}/daily-schedule?date=AAAA-MM-DD`](#3-escala-do-dia--get-garagescodedaily-scheduledateaaaa-mm-dd)
  - [4. Exportação de largura fixa — `GET /garages/{code}/export?date=AAAA-MM-DD`](#4-exportação-de-largura-fixa--get-garagescodeexportdateaaaa-mm-dd)
  - [5. Cancelar — `POST /trips/{id}/cancel`](#5-cancelar--post-tripsidcancel)
  - [Erros](#erros)
- [Arquitetura](#arquitetura)
- [Principais decisões](#principais-decisões)
- [Ambiguidades](#ambiguidades)
- [O que ficou de fora e como eu faria](#o-que-ficou-de-fora-e-como-eu-faria)
- [Tempo gasto](#tempo-gasto)

## Como iniciar o serviço

1. Inicie a API e o banco:

   ```sh
   docker compose up --build      # ou: make up
   ```

2. Verifique a API. A API usa a porta `8080` do host, só em `127.0.0.1`:

   ```sh
   curl -s localhost:8080/healthz      # resposta: {"status":"ok"}
   ```

   Se a resposta não for `{"status":"ok"}`, aguarde alguns segundos e execute o
   comando outra vez.

A API aplica as migrations (schema e seed) quando inicia. Depois, ela carrega os
fusos dos terminais. Se um fuso for inválido, a API não inicia. O compose
verifica a saúde da API com o próprio binário (`/api -healthcheck`).

**NOTA:** Se outro processo já usa a porta 8080 do host, defina outra porta com
`API_PORT`:

```sh
API_PORT=18080 docker compose up --build
```

**ATENÇÃO:** O comando `make down` remove os containers **e o volume** do banco.
Todos os dados gravados são apagados.

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `DATABASE_URL` | Sem padrão (obrigatória) | Conexão com o PostgreSQL. O compose define este valor. |
| `HTTP_ADDR` | `:8080` | Endereço que a API escuta dentro do container. |
| `DRIVER_MIN_REST` | `8h` | Descanso mínimo do motorista, como duração Go (por exemplo `8h` ou `7h30m`). Vale na alocação e na revalidação do sync. |
| `API_PORT` | `8080` | Porta do host que o compose publica. |

### Dados do seed

O arquivo [migrations/00002_seed.sql](migrations/00002_seed.sql) grava estes dados:

- As garagens `GAR01` e `GAR02`.
- Os 6 terminais do enunciado.
- 3 motoristas e 3 veículos em cada garagem. Na `GAR01`, os motoristas são
  `12345`, `23456` e `87654321`, e os veículos são `40512`, `40513` e `A1B2C3`.

O seed não grava viagens. As viagens entram pelo sync, como no processo real.

## Como executar os testes

```sh
make test                     # todos os testes, com -race (o Docker é necessário)
make test-docker              # os mesmos testes num container, sem Go no host
go test -short ./...          # só os testes unitários (o Docker não é necessário)
make cover                    # cobertura de ./internal/... (grava coverage.out)
```

O CI ([.github/workflows/ci.yml](.github/workflows/ci.yml)) executa `gofmt`,
`go vet`, `govulncheck` e os testes com `-race`.

Os testes de integração usam o **testcontainers**. O testcontainers inicia um
PostgreSQL 16 real para cada pacote. Por isso, o Docker deve estar em execução
para o `make test`. A flag `-short` pula os testes de integração.

### Cobertura

A cobertura total do `make cover` é **90,8%**. A meta para cada contexto é 80%
ou mais:

| Pacote | Cobertura |
|--------|-----------|
| `kernel` | 100,0% |
| `legacysync` | 85,6% |
| `legacysync/domain` | 98,7% |
| `dispatch` | 86,6% |
| `dispatch/domain` | 100,0% |
| `schedule` | 92,0% |
| `schedule/domain` | 100,0% |

### Testes principais

- **Concorrência:** 10 goroutines tentam alocar o mesmo motorista ao mesmo tempo.
  Outro teste faz o mesmo com um veículo. Só uma alocação passa. As outras
  recebem `409`. Em outro teste, 10 goroutines alocam a mesma viagem, cada uma
  com um par diferente. Todas passam, e sobra uma só alocação. Os testes passam
  sempre com `-count=20`.
- **Ordem dos erros:** um pedido com um problema de cadastro e um conflito
  recebe `422`. A alocação anterior continua.
- **Integração entre contextos** ([internal/integration](internal/integration)): uma
  alocação e um sync alteram a mesma viagem ao mesmo tempo. O sync reagenda ou
  cancela a viagem.
- **Retry:** um teste força um deadlock no primeiro `COMMIT` da alocação, do
  cancelamento e do sync. A segunda tentativa confirma. O banco guarda só o
  efeito dela.
- **Fusos:** a viagem CBA → GYN muda de fuso e passa da meia-noite. Outros testes
  usam horários inexistentes e ambíguos em datas reais de horário de verão
  (2018–2019). Um fuso vazio, `Local` ou desconhecido impede a API de subir.
- **Fuzz:** `FuzzToUTC` confere que o parse do horário local nunca aceita outro
  formato. `FuzzEncode` confere que toda linha do export tem 80 caracteres. O
  `make test` roda só as entradas semente. Para gerar entradas novas:
  `go test -run '^$' -fuzz=FuzzToUTC -fuzztime=30s ./internal/kernel`.
- **Export:** um golden file em
  [internal/schedule/testdata](internal/schedule/testdata)
  controla o arquivo. Um teste compara a linha de detalhe do enunciado com uma
  string escrita à mão.
- **Fronteiras:** um teste em [internal/archtest](internal/archtest) lê os imports
  do código. Ele falha se um `domain` importa banco ou HTTP, ou se um contexto
  importa o `domain` de outro contexto.
- **Spec OpenAPI:** um teste compara as rotas registradas no `main` com os paths
  de `docs/openapi.yaml`. Se uma rota muda e a spec não, o teste falha.

## Exemplos de uso

O arquivo [docs/openapi.yaml](docs/openapi.yaml) contém o contrato completo, no
formato OpenAPI 3.1. O contrato inclui os schemas e os códigos de erro de cada
endpoint.

Com a API em execução, abra o Swagger UI em http://localhost:8080/docs. Use o
"Try it out" para enviar requisições à API. A spec está em `/docs/openapi.yaml`.

**NOTA:** A página carrega o Swagger UI de um CDN. Sem acesso à internet, a página
não aparece, mas a spec continua disponível.

Execute os exemplos na sequência abaixo, em um banco novo (`make down && make up`).
As respostas abaixo são respostas reais.

### 1. Sincronizar viagens — `POST /sync/trips`

O lote tem 3 viagens. A primeira é a viagem do enunciado. A terceira é inválida
de propósito.

```sh
curl -s -X POST localhost:8080/sync/trips -H 'Content-Type: application/json' -d '{
  "trips": [
    {
      "external_id": "V20261201001",
      "garage_code": "GAR01",
      "line_code": "L1020",
      "origin": "CBA",
      "destination": "GYN",
      "departure": "2026-12-01T20:00:00",
      "arrival": "2026-12-02T11:00:00",
      "status": "scheduled",
      "updated_at": "2026-12-01T14:05:00Z"
    },
    {
      "external_id": "V20261201002",
      "garage_code": "GAR01",
      "line_code": "L2030",
      "origin": "BSB",
      "destination": "MAO",
      "departure": "2026-12-01T08:00:00",
      "arrival": "2026-12-01T18:30:00",
      "status": "scheduled",
      "updated_at": "2026-12-01T14:05:00Z"
    },
    {
      "external_id": "V20261201003",
      "garage_code": "GAR01",
      "line_code": "L3040",
      "origin": "GYN",
      "destination": "GYN",
      "departure": "2026-12-01T09:00:00",
      "arrival": "2026-12-01T10:00:00",
      "status": "scheduled",
      "updated_at": "2026-12-01T14:05:00Z"
    }
  ]
}'
```

```json
{
  "summary": {
    "received": 3,
    "created": 2,
    "updated": 0,
    "unchanged": 0,
    "ignored_stale": 0,
    "failed": 1
  },
  "results": [
    {
      "index": 0,
      "external_id": "V20261201001",
      "status": "created"
    },
    {
      "index": 1,
      "external_id": "V20261201002",
      "status": "created"
    },
    {
      "index": 2,
      "external_id": "V20261201003",
      "status": "failed",
      "error": {
        "code": "invalid_field",
        "message": "destination must differ from origin",
        "field": "destination"
      },
      "errors": [
        {
          "code": "invalid_field",
          "message": "destination must differ from origin",
          "field": "destination"
        }
      ]
    }
  ]
}
```

- Um item com erro traz todos os erros em `errors`. O campo `error` repete o
  primeiro.
- Se você enviar o mesmo lote outra vez, os itens válidos recebem `unchanged`. O
  serviço não duplica viagens. Uma versão mais antiga recebe `ignored_stale`.

### 2. Alocar motorista e veículo — `POST /trips/{id}/allocate`

```sh
curl -s -X POST localhost:8080/trips/V20261201001/allocate \
  -H 'Content-Type: application/json' -d '{
  "driver_registration": "12345",
  "vehicle_prefix": "40512"
}'
```

```json
{
  "external_id": "V20261201001",
  "driver_registration": "12345",
  "vehicle_prefix": "40512"
}
```

Depois, aloque o mesmo motorista na viagem `V20261201002`. Esta viagem chega a
Manaus às 18:30 (`-04:00`). A viagem `V20261201001` parte de Cuiabá às 20:00
(`-04:00`). O descanso entre as duas é de 1h30, e o mínimo é 8h. A API recusa a
alocação com `409`:

```json
{
  "error": {
    "code": "driver_rest_violation",
    "message": "driver would not have the minimum rest relative to trip V20261201001"
  },
  "violations": [
    {
      "code": "driver_rest_violation",
      "message": "driver would not have the minimum rest relative to trip V20261201001",
      "conflicting_trip": "V20261201001"
    }
  ]
}
```

- O campo `violations` lista todos os conflitos. O campo `error` repete o
  primeiro.

Agora aloque o motorista `34567` e o veículo `50601` na viagem `V20261201002`. Os
dois são da garagem `GAR02`. A API recusa a alocação com `422` e informa os dois
problemas:

```json
{
  "error": {
    "code": "driver_garage_mismatch",
    "message": "driver 34567 belongs to garage GAR02, trip belongs to GAR01"
  },
  "errors": [
    {
      "code": "driver_garage_mismatch",
      "message": "driver 34567 belongs to garage GAR02, trip belongs to GAR01",
      "field": "driver_registration"
    },
    {
      "code": "vehicle_garage_mismatch",
      "message": "vehicle 50601 belongs to garage GAR02, trip belongs to GAR01",
      "field": "vehicle_prefix"
    }
  ]
}
```

- O campo `errors` lista os problemas do motorista e do veículo. O motorista vem
  primeiro, e o campo `error` repete esse primeiro problema.

### 3. Escala do dia — `GET /garages/{code}/daily-schedule?date=AAAA-MM-DD`

```sh
curl -s 'localhost:8080/garages/GAR01/daily-schedule?date=2026-12-01'
```

```json
{
  "garage_code": "GAR01",
  "date": "2026-12-01",
  "trips": [
    {
      "external_id": "V20261201002",
      "line_code": "L2030",
      "origin": "BSB",
      "destination": "MAO",
      "departure": "2026-12-01T08:00:00-03:00",
      "arrival": "2026-12-01T18:30:00-04:00",
      "status": "scheduled",
      "allocation": null
    },
    {
      "external_id": "V20261201001",
      "line_code": "L1020",
      "origin": "CBA",
      "destination": "GYN",
      "departure": "2026-12-01T20:00:00-04:00",
      "arrival": "2026-12-02T11:00:00-03:00",
      "status": "scheduled",
      "allocation": {
        "driver_registration": "12345",
        "vehicle_prefix": "40512"
      }
    }
  ]
}
```

- A partida está no fuso do terminal de origem. A chegada está no fuso do
  terminal de destino. Os dois horários incluem o offset.
- Uma data com formato incorreto recebe `400 invalid_date`.
- Uma garagem que não existe recebe `404 garage_not_found`.

### 4. Exportação de largura fixa — `GET /garages/{code}/export?date=AAAA-MM-DD`

```sh
curl -s -OJ 'localhost:8080/garages/GAR01/export?date=2026-12-01'   # grava escala-GAR01-20261201.txt
```

```
1GAR01 2026120120261201012212
2000001V20261201002L2030 BSBMAO20261201080020261201183000000000      P
2000002V20261201001L1020 CBAGYN2026120120002026120211000001234540512 A
9000002000000000001
```

Cada linha tem 80 caracteres e um `\n`. Este exemplo não mostra os brancos à
direita. A segunda linha de detalhe é igual à linha do enunciado. Só a sequência
(`000002`) é diferente.

### 5. Cancelar — `POST /trips/{id}/cancel`

```sh
curl -s -X POST localhost:8080/trips/V20261201001/cancel
```

```json
{
  "external_id": "V20261201001",
  "status": "cancelled",
  "allocation_released": true
}
```

- O cancelamento é idempotente. Se você repetir a chamada, a resposta é `200`
  sem o campo `allocation_released`.
- Uma viagem que não existe recebe `404 trip_not_found`.
- A viagem cancelada continua na escala e no export. A situação muda para `C`, e
  a linha não tem motorista nem veículo:

```
2000002V20261201001L1020 CBAGYN20261201200020261202110000000000      C
```

O legado pode reativar a viagem. Envie uma versão mais nova com `scheduled`:

```sh
curl -s -X POST localhost:8080/sync/trips -H 'Content-Type: application/json' -d '{
  "trips": [
    {
      "external_id": "V20261201001",
      "garage_code": "GAR01",
      "line_code": "L1020",
      "origin": "CBA",
      "destination": "GYN",
      "departure": "2026-12-01T20:00:00",
      "arrival": "2026-12-02T11:00:00",
      "status": "scheduled",
      "updated_at": "2026-12-01T15:00:00Z"
    }
  ]
}'
```

```json
{
  "summary": {
    "received": 1,
    "created": 0,
    "updated": 1,
    "unchanged": 0,
    "ignored_stale": 0,
    "failed": 0
  },
  "results": [
    {
      "index": 0,
      "external_id": "V20261201001",
      "status": "updated",
      "reactivated": true
    }
  ]
}
```

A viagem volta sem alocação. No export, a situação muda para `P`.

### Erros

Todos os erros usam o formato `{"error":{"code","message"}}`. Na alocação, o
`409` de conflito também traz `violations`, e o `422` também traz `errors`. Os
dois campos listam todos os problemas. O campo `error` repete o primeiro.

| Status | Quando a API usa este status |
|--------|------------------------------|
| `400` | O formato da requisição está incorreto, por exemplo um JSON inválido ou uma `date` inválida. |
| `404` | O recurso do path não existe (`trip_not_found`, `garage_not_found`). |
| `409` | A operação viola uma regra (`driver_overlap`, `driver_rest_violation`, `vehicle_overlap`, `trip_cancelled`). |
| `422` | O corpo é válido, mas os dados não são consistentes. Por exemplo: o motorista ou o veículo não existe ou é de outra garagem, ou o lote está vazio ou tem mais de 1000 itens. |

No sync, a resposta é sempre `200`. Os erros de cada item estão em `results`.

Toda resposta traz o header `X-Request-Id`. Se a requisição envia um
`X-Request-Id` válido, a API usa o mesmo valor. O log da requisição e os logs
de erro e de retry trazem esse id como `request_id`.

## Arquitetura

O código tem três bounded contexts e um shared kernel:

![Bounded contexts](docs/bounded-contexts.png)

```
cmd/api/                 wiring, servidor HTTP e healthcheck
internal/legacysync/     contexto do sync: recebe as viagens do legado
internal/dispatch/       contexto do despacho: aloca e cancela viagens
internal/schedule/       contexto da escala: escala do dia e export
internal/kernel/         shared kernel: status, situação A/P/C, intervalo, fusos
internal/platform/       config, db, httpx, reqlog, clock, health, apidocs, testdb
internal/integration/    testes de concorrência entre contextos
internal/archtest/       teste das fronteiras entre os pacotes
migrations/              goose: schema e seed (embutidos no binário)
docs/                    database.md, openapi.yaml e ADRs 0001–0006 (em decisions/)
```

Cada contexto tem a mesma forma:

- `domain/` contém os tipos, as regras e os erros. Ele não acessa o banco e não
  conhece HTTP.
- `store.go` contém o SQL.
- O caso de uso abre a transação, chama o SQL e pede a decisão ao `domain`. A
  escala só lê, então não usa transação.
- `http.go` contém os handlers e traduz os erros do `domain`. No `dispatch` e no
  `legacysync`, uma tabela liga cada erro ao `code` da resposta. No `schedule`,
  só a garagem inexistente vira `404`.

O sync usa duas funções do `dispatch`. `ReleaseAllocation` libera a alocação
quando o legado cancela a viagem. `Revalidate` aplica as regras da alocação
quando o legado muda o horário ou a garagem. As duas rodam na mesma transação do
sync. Não há eventos entre os contextos.

A [ADR 0001](docs/decisions/0001-arquitetura-contextos.md) explica esta
estrutura.

O documento [docs/database.md](docs/database.md) mostra o diagrama do banco, as
relações, as restrições e as regras que só o código controla.

## Principais decisões

| Decisão | Motivo | ADR |
|---------|--------|-----|
| Separar o código em três bounded contexts com domínio puro. As regras não conhecem HTTP. | Cada regra fica em um só lugar, em uma função pura testada sem banco. A escala só lê, e o sync só revalida ou libera a alocação pela API do despacho. | [0001](docs/decisions/0001-arquitetura-contextos.md) |
| Acessar o banco com o pgx e SQL escrito à mão. Só o goose altera o schema, com SQL puro. | O SQL mostra os locks e as consultas de conflito. As migrations ficam versionadas, e o Postgres oferece exclusion constraints nativas. | [0002](docs/decisions/0002-stack.md) |
| Gravar os instantes em UTC (`timestamptz`) e gravar também a `departure_local_date`. A conversão recusa horários inexistentes e ambíguos. A API carrega e valida os fusos na subida. A tzdata vai embutida no binário. | As regras comparam instantes. A escala filtra pelo dia local da origem sem conversão na leitura. O serviço nunca escolhe um offset sem avisar. Um fuso inválido aparece no deploy, não numa requisição. | [0003](docs/decisions/0003-tempo-e-fusos.md) |
| O sync usa uma transação por item, com `SELECT … FOR UPDATE`. O `updated_at` é comparado com o lock ativo. O legado pode reativar uma viagem cancelada. Uma mudança de horário ou de garagem revalida a alocação com as regras da alocação. | O enunciado pede idempotência, ordem correta e isolamento de falhas. O legado é a fonte da verdade. O despachante só realoca quando o motorista ou o veículo deixou de servir. | [0004](docs/decisions/0004-sincronizacao-de-viagens.md) |
| Travar as linhas sempre na mesma ordem: viagem, motorista, veículo. As exclusion constraints são uma segunda proteção. Toda escrita usa READ COMMITTED explícito. Um deadlock ou uma falha de serialização repete a transação, até 3 tentativas. | Uma constraint não consegue controlar o descanso. O lock coloca os despachantes em fila. A ordem fixa impede o deadlock entre os locks da aplicação. O retry cobre as esperas que o banco cria sozinho. A constraint impede a sobreposição no banco. | [0005](docs/decisions/0005-alocacao-e-concorrencia.md) |
| Decidir as ambiguidades da escala e do export: offset, ordem, `\n` final, sem truncar, só ASCII. | O enunciado pede que as ambiguidades sejam decididas e registradas. | [0006](docs/decisions/0006-ambiguidades.md) |

## Ambiguidades

A [ADR 0006](docs/decisions/0006-ambiguidades.md) numera todas as ambiguidades
(`A-01` a `A-35`) e diz onde cada decisão está. As principais:

- **Horário de verão:** um horário local inexistente ou ambíguo falha com
  `invalid_local_time`. O serviço não escolhe um offset.
- **Versões do legado:** o mesmo `updated_at` recebe `unchanged`. Um mais antigo
  recebe `ignored_stale`. Uma versão mais nova com `scheduled` reativa uma viagem
  cancelada, sem alocação.
- **Reagendamento:** o sync aplica as regras da alocação de novo. A alocação só
  sai se deixou de valer, e `release_reason` diz por quê.
- **Export:** a API nunca trunca um campo, só aceita ASCII imprimível e termina
  toda linha com `\n`, inclusive o rodapé.

## O que ficou de fora e como eu faria

- **Eventos entre contextos.** Os contextos se chamam na mesma transação. Eventos
  com outbox só fazem sentido se um contexto virar outro serviço.
- **Cadastros e autenticação.**
  - Endpoints de CRUD para motoristas, veículos, garagens e terminais.
  - Um token de serviço para o legado.
  - Usuários para os despachantes, com acesso limitado por garagem.
- **Sync assíncrono para lotes grandes.** Para lotes com mais de 1000 itens, a API
  responde `202` com um id de lote. Um worker processa o lote. O cliente consulta
  o resultado depois.
- **Métricas e lint.** Métricas de latência e de erro por endpoint. O
  `golangci-lint` no CI. Hoje o `make lint` executa só o `go vet`.

## Tempo gasto

O trabalho levou cerca de **3h50**. Este tempo inclui:

- a análise do enunciado e das ambiguidades;
- a implementação, com os testes;
- as ADRs e este README.
