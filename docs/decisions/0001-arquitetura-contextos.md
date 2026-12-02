# ADR 0001 — Arquitetura: bounded contexts e domínio puro

- **Status:** aceita
- **Data:** 2026-12-01

## Contexto

O desafio tem cinco casos de uso: sincronização de viagens, alocação,
cancelamento, escala do dia e exportação em largura fixa.

Os casos de uso formam três grupos com responsabilidades diferentes:

- o sync traduz e aplica as versões que o legado envia;
- a alocação e o cancelamento decidem quem dirige o quê, sob concorrência;
- a escala e o export só leem.

Algumas regras são usadas por mais de um grupo: o status da viagem, a situação
A/P/C, o intervalo semiaberto e a conversão do horário local. A regra "liberar
a alocação" é usada pelo cancelamento e pelo sync. Se cada grupo tivesse uma
cópia destas regras, as cópias podiam divergir.

As regras também precisam de testes rápidos, sem banco e sem HTTP.

## Decisão

### Três contextos e um kernel

| Pacote | Responsabilidade | Rotas |
|--------|------------------|-------|
| `internal/legacysync` | Integração com o legado: validar, traduzir e aplicar cada versão | `POST /sync/trips` |
| `internal/dispatch` | Despacho: alocar e cancelar | `POST /trips/{id}/allocate`, `POST /trips/{id}/cancel` |
| `internal/schedule` | Escala: ler e exportar | `GET /garages/{code}/daily-schedule`, `GET /garages/{code}/export` |
| `internal/kernel` | Shared kernel: `TripStatus`, `Situation` (A/P/C), `Interval`, `Zones`, `ToUTC` e `LocalDate` | — |

O kernel só tem tipos e regras puras. Ele importa só a biblioteca padrão.

### Dentro de cada contexto

- `domain/`: tipos, regras e erros. Importa só a biblioteca padrão e o kernel.
- `store.go`: funções SQL concretas. As escritas recebem a transação. Nenhuma
  função do `store.go` decide regra.
- O caso de uso como funções simples (`Allocate`, `Cancel`, `SyncItem`,
  `Apply`). Ele abre a transação, chama o SQL e pede a decisão ao domínio. A
  escala só lê: o `http.go` chama `ForGarageDate` direto, sem transação.
- `http.go`: handlers, DTOs de resposta e a tradução de erro.

As regras principais são puras e testadas sem banco:

- `dispatch/domain.Check`: sobreposição e descanso;
- `legacysync/domain.Decide`: versão igual ou mais antiga, reativação e o que
  fazer com a alocação (manter, revalidar ou liberar);
- `legacysync/domain.Validate` e `Resolve`: validação do item e conversão para
  UTC;
- `kernel.TripStatus.Situation`: a situação A/P/C.

### Erros de domínio

- Cada regra tem uma sentinela (`dispatch/domain.ErrTripCancelled`,
  `legacysync/domain.ErrUnknownTerminal`…). O erro carrega a sentinela e a
  mensagem para o cliente. `errors.Is` encontra a regra.
- No `dispatch`, uma tabela no `http.go` liga cada sentinela ao status e ao
  `code`. É o único lugar do contexto que conhece HTTP. Um erro fora da tabela
  vira `500`.
- No `legacysync`, a tabela liga cada sentinela ao `code` do item. Uma
  sentinela fora da tabela vira `internal_error` no item.
- No `schedule`, o `http.go` traduz `ErrGarageNotFound` para `404`. O `400
  invalid_date` nasce no próprio `http.go`, que lê o parâmetro `date`.

### Comunicação entre contextos

- Um contexto só importa o pacote raiz de outro contexto. O `domain/` é
  interno.
- O `legacysync` chama duas funções publicadas do `dispatch`, sempre na mesma
  transação do sync e com a viagem já travada:
  - `ReleaseAllocation(ctx, tx, tripID)`, quando o legado cancela a viagem;
  - `Revalidate(ctx, tx, …)`, quando o legado muda o horário ou a garagem. Ela
    aplica as regras da alocação (`Check`) e mantém ou libera a alocação.
- O `legacysync` usa `dispatch.ErrorCode` para mostrar o motivo da liberação com
  os mesmos codes da alocação.
- Não há eventos nem outbox. A revalidação precisa ser atômica com o
  reagendamento. Com um evento, existiria uma janela com uma alocação inválida.
- `schedule` não importa os outros contextos.

### Regras verificadas por teste

O teste `internal/archtest` lê os imports do código de produção e falha se:

- o kernel ou um `domain/` importa algo além da biblioteca padrão e do kernel;
- um contexto importa o `domain/` de outro, ou depende de um contexto fora do
  sentido `legacysync` → `dispatch`;
- um pacote de `internal/platform` importa um contexto;
- um arquivo de contexto que não é `http.go` importa `net/http` ou
  `platform/httpx`.

### Tags JSON nas entradas

`legacysync/domain.TripInput` e `dispatch/domain.Assignment` têm tags JSON.
Os dois são o contrato de entrada: o registro do legado e o pedido do
despachante. Uma cópia sem tags no `http.go` seria um tipo sem regra. As tags
não criam import. As respostas sempre usam DTOs no `http.go`.

## Alternativas consideradas

- **Camadas globais** (`domain/` → `service/` → `store/` → `httpapi/`).
  Funciona, mas espalha cada caso de uso por quatro pacotes e põe as regras do
  sync e da alocação no mesmo `domain`.
- **Vertical slices (um pacote por endpoint).** Cada endpoint fica isolado, mas
  as regras comuns ficam duplicadas ou num pacote "shared" sem dono. O export e
  a escala precisam da mesma consulta.
- **Um `internal/domain` único.** Um pacote de domínio para tudo não mostra que
  a escala só lê e que o sync só mexe na alocação pela API do despacho.
- **DDD tático completo** (agregados, repositório por agregado, eventos). O
  domínio tem poucas regras. Um repositório genérico ou uma interface com uma
  só implementação não protege nenhuma regra.
- **Eventos com outbox entre contextos.** Faz sentido se um contexto virar
  outro serviço. Aqui cria uma janela de inconsistência sem ganho.

## Consequências

- Uma mudança de regra fica em uma função pura com teste de tabela. Por exemplo,
  a reativação pelo legado está só em `Decide`.
- O sync depende do `dispatch` pela API publicada. A alocação e a revalidação no
  reagendamento usam a mesma regra (`Check`) e os mesmos locks.
- O código tem mais pacotes (3 contextos, 3 `domain/` e o kernel). Cada pacote
  tem uma responsabilidade.
- As fixtures de teste têm os próprios tipos em `platform/testdb`.
