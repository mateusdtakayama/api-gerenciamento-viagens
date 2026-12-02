# ADR 0005 — Alocação, cancelamento e concorrência

- **Status:** aceita
- **Data:** 2026-12-01

## Contexto

`POST /trips/{id}/allocate` aloca motorista e veículo a uma viagem. As regras do
enunciado:

- um motorista não pode estar em duas viagens sobrepostas, e um veículo também não;
- o motorista precisa de um descanso mínimo (`DRIVER_MIN_REST`, padrão 8h) entre
  viagens;
- essas regras valem mesmo com dois despachantes alocando ao mesmo tempo;
- uma nova alocação substitui a anterior, e viagens canceladas não podem ser
  alocadas.

`POST /trips/{id}/cancel` cancela a viagem, libera os recursos e mantém o histórico.

## Decisão

### Regras

- Os intervalos são semiabertos `[partida, chegada)` e comparados como instantes
  UTC, nunca pelo horário de parede (ADR 0003). Uma viagem que chega exatamente na
  hora em que outra parte não sobrepõe a ela.
- O descanso vale **só para o motorista** e é checado **nos dois lados**: em
  relação à viagem anterior e à seguinte. Descanso igual a `DRIVER_MIN_REST` é
  aceito. O veículo tem apenas a regra de não sobrepor.
- As regras ficam em uma função pura (`dispatch/domain.Check`). Ela devolve
  **todas** as violações, em ordem determinística: `driver_overlap` →
  `driver_rest_violation` → `vehicle_overlap` e, dentro de cada regra, a viagem
  de partida mais cedo (no empate, o menor `external_id`). Uma viagem que
  conflita com o motorista e com o veículo gera duas violações. O despachante vê
  todos os conflitos em uma resposta e corrige em uma tentativa.
- Motorista e veículo precisam ser da garagem da viagem.
- Alocar uma viagem que já partiu é **permitido**, para admitir correção
  retroativa. O enunciado não proíbe.

### Concorrência

A alocação roda em uma transação com locks de linha na ordem fixa
**viagem → motorista → veículo**. A viagem usa `FOR UPDATE`, porque o sync pode
alterar `departure`/`arrival`, que fazem parte da chave referenciada pela FK
composta. Motorista e veículo usam `FOR NO KEY UPDATE`: ele conflita consigo
mesmo (serializa quem disputa o recurso), mas não bloqueia o `FOR KEY SHARE`
das checagens de FK de outras tabelas que referenciam essas linhas.

- **Lock do motorista.** Serializa as alocações que disputam o mesmo motorista.
  É o que garante o descanso, porque uma regra de "distância mínima" não cabe numa
  exclusion constraint de forma simples.
- **Lock do veículo.** Serializa as disputas pelo mesmo veículo.
- **Lock da viagem.** Serializa a alocação com o sync do legado e com o
  cancelamento da mesma viagem, então a alocação nunca grava um intervalo
  desatualizado. A FK composta `(trip_id, departure, arrival)` também garante isso.
- **Ordem fixa.** Evita deadlock entre os caminhos de escrita (próxima seção).

As checagens são feitas sob esses locks, sobre as alocações de outras viagens. A
própria viagem fica de fora, para que trocar só o veículo não conflite consigo
mesma. Depois, a alocação anterior é apagada e a nova é inserida.

### Por que a ordem fixa evita deadlock

Um deadlock exige um ciclo de espera: a transação A segura o lock 1 e espera o
lock 2, enquanto B segura o lock 2 e espera o lock 1. Todos os caminhos de
escrita pegam os locks na mesma ordem total:

- a alocação trava uma viagem, depois o motorista, depois o veículo;
- o sync trava uma viagem e, ao revalidar, o motorista e depois o veículo
  (`dispatch.Revalidate` usa a mesma função da alocação);
- o cancelamento trava só a viagem.

Nenhuma transação segura um lock "de baixo" (veículo) enquanto espera um "de
cima" (motorista ou viagem). Então o ciclo não se forma entre esses locks.

O banco também cria esperas que o código não controla: a checagem de FK, a
checagem das exclusion constraints e o `INSERT … ON CONFLICT` do sync esperam
outras transações em andamento. Um caminho de escrita novo também pode esquecer
a ordem. O retry (abaixo) cobre o que fica fora dessa garantia.

### Nível de isolamento e retry

Toda transação de escrita (alocação, cancelamento e cada item do sync) passa
por `platform/db.WithTx`. A função pede **READ COMMITTED** de forma explícita,
então o comportamento não depende do `default_transaction_isolation` do
servidor.

O código depende de READ COMMITTED:

- Em READ COMMITTED, cada instrução usa um snapshot novo. Depois que um
  `SELECT … FOR UPDATE` espera outra transação, a instrução seguinte vê o que
  ela gravou. As consultas de conflito, que rodam depois dos locks, leem as
  alocações mais recentes.
- Em REPEATABLE READ, o snapshot fica preso à primeira consulta da transação.
  Se a linha travada mudou durante a espera, o Postgres falha com `40001`. Mesmo
  sem essa falha, as consultas de conflito leriam alocações antigas: duas
  alocações do mesmo motorista poderiam passar, uma sem ver a outra. A exclusion
  constraint ainda pegaria a sobreposição, mas não o descanso.

`WithTx` repete a transação inteira quando ela falha com `40P01` (deadlock) ou
`40001` (falha de serialização), inclusive no `COMMIT`:

- até 3 tentativas no total;
- antes de repetir, espera `tentativa × 10ms` mais um jitter entre 0 e 10ms, e
  registra um log de aviso com a tentativa e o SQLSTATE;
- se o `ctx` acaba (cliente desconectou ou timeout), para e devolve o erro do
  `ctx`;
- um erro de regra (por exemplo, `409` ou `422`) ou outro erro de banco volta
  na hora, sem nova tentativa;
- se as 3 tentativas falham, devolve o último erro, que vira
  `500 internal_error`, e registra a desistência no log.

Cada tentativa reescreve o resultado inteiro. Então a resposta é sempre a da
tentativa confirmada.

As exclusion constraints de `trip_allocations` (motorista e veículo, `tstzrange
'[)'`) são a **rede de segurança**. Se algum caminho contornar os locks, o banco
ainda recusa a sobreposição, e o `23P01` vira `409 driver_overlap` ou
`vehicle_overlap` em vez de `500`.

Os testes de concorrência disparam 10 goroutines contra o mesmo motorista
(sobreposição e descanso) e contra o mesmo veículo. Em todos, exatamente uma
alocação passa e as outras recebem `409`. Outro teste dispara 10 goroutines
contra a mesma viagem, cada uma com um par livre: o lock da viagem as põe em
fila, todas passam e sobra uma só alocação. Os testes são estáveis com
`-count=20`.

A serialização entre contextos fica em `internal/integration`: alocação disputando
com o sync reagendando a mesma viagem (nenhum erro de infraestrutura, vence a
versão mais nova e a alocação que sobra usa o intervalo atual) e com o
cancelamento, local ou pelo sync (a viagem termina cancelada e sem alocação).

Outro teste de integração força um `40P01` no primeiro `COMMIT` de cada caminho
de escrita (alocação, cancelamento e sync). A segunda tentativa confirma, e a
resposta e o banco mostram só o efeito dela.

### Contrato e erros

- O `{id}` é o `external_id`.
- `404` fica só para o recurso do path (`trip_not_found`).
- Problemas no corpo são `422`:
  - `invalid_field`;
  - `unknown_driver` e `unknown_vehicle`;
  - `driver_garage_mismatch` e `vehicle_garage_mismatch`.
- O `422` lista em `errors: [{code, message, field}]` os problemas do motorista
  e do veículo, motorista primeiro. A checagem tem duas fases, como no sync
  (ADR 0004): primeiro o formato dos dois campos, sem tocar no banco; depois a
  existência e a garagem dos dois. O veículo é travado mesmo quando o motorista
  já falhou, então a ordem dos locks não muda.
- Os `409` são `trip_cancelled`, `driver_overlap`, `driver_rest_violation` e
  `vehicle_overlap`. Um conflito de regra lista todas as violações em
  `violations: [{code, message, conflicting_trip}]`. O `conflicting_trip` fica
  ausente quando só a exclusion constraint percebeu o conflito. O
  `trip_cancelled` não traz `violations`.
- O campo `error` sempre repete o primeiro item da lista. Um cliente simples lê
  só `error` e não precisa conhecer as listas.
- No sync, a revalidação usa as mesmas funções, e o `release_reason` mostra só o
  primeiro problema.
- Repetir o mesmo motorista e veículo responde `200` sem alterar nada. Uma
  substituição real responde `replaced: true`.
- `Assignment.Validate` e `Allocate` devolvem erros de domínio
  (`dispatch/domain.Error`, com uma sentinela por regra). Vários problemas vêm
  juntos em `dispatch/domain.Errors`. Para `errors.Is`, `errors.As` e
  `Error()`, essa lista se comporta como o primeiro item. Eles não conhecem o
  status HTTP. Uma tabela em `dispatch/http.go` liga cada sentinela ao status e
  ao `code` ([ADR 0001](0001-arquitetura-contextos.md)). As funções retornam
  `error` (nunca o ponteiro concreto), para evitar o *typed nil*.

### Cancelamento

- É idempotente: cancelar uma viagem já cancelada responde `200` sem
  `allocation_released`.
- A alocação é apagada **antes** do `UPDATE` de `status` (o mesmo padrão do sync,
  ADR 0004). A viagem nunca é apagada.
- Não altera `source_updated_at`. Uma versão mais nova do legado ainda é
  aplicada: com `cancelled`, atualiza os campos; com `scheduled`, reativa a
  viagem sem alocação. O legado é a fonte da verdade (ADR 0004).

### Viagem cancelada não tem alocação

O banco não tem um CHECK para esta regra, porque a alocação fica em outra
tabela. Os locks garantem a regra:

- a alocação trava a viagem (`FOR UPDATE`) e recusa uma viagem cancelada com
  `409 trip_cancelled`;
- o cancelamento, pela API ou pelo sync, trava a mesma viagem e apaga a
  alocação **antes** de mudar o `status`;
- a reativação pelo sync devolve a viagem sem alocação.

Os três caminhos pegam o mesmo lock da viagem. Então uma alocação e um
cancelamento da mesma viagem nunca se intercalam: o segundo espera o primeiro
terminar e lê o `status` atualizado. Os testes de integração cobrem os três
caminhos e a disputa concorrente entre alocação e cancelamento.

### Por que a alocação fica numa tabela separada

- **A FK composta mantém o intervalo em sincronia.** `trip_allocations`
  referencia `trips (id, departure, arrival)` com `ON UPDATE CASCADE`. Quando o
  sync muda o horário de uma viagem alocada, o banco copia o intervalo novo para
  a alocação. A alocação nunca guarda um intervalo diferente do da viagem.
- **As exclusion constraints só veem viagens alocadas.** As constraints de
  motorista e veículo ficam em `trip_allocations`, sem `WHERE` nem colunas
  anuláveis. Uma viagem pendente ou cancelada não tem linha, então não entra na
  checagem.
- **Um histórico de alocações cabe naturalmente.** Hoje o serviço não guarda
  histórico. Se for preciso, uma tabela append-only ao lado de
  `trip_allocations` pode guardar quem alocou e quando, sem mudar `trips`.

## Alternativas consideradas

- **Só exclusion constraints, sem locks.** Resolvem a sobreposição, mas não o
  descanso. Seria preciso desnormalizar um intervalo alargado (`arrival +
  minRest`) na tabela, o que prende a configuração ao dado gravado: mudar o
  `DRIVER_MIN_REST` exigiria regravar tudo.
- **Isolamento `SERIALIZABLE`.** Também resolve, sem locks explícitos. Mas cada
  disputa pelo mesmo motorista vira uma falha de serialização em vez de uma
  espera. Com vários despachantes no mesmo motorista, as transações repetiriam
  muitas vezes e poderiam esgotar as tentativas. O lock explícito é mais
  previsível e mais fácil de explicar. O retry existe para o caso raro, não
  como mecanismo principal.
- **Isolamento `REPEATABLE READ`.** As consultas de conflito leriam um snapshot
  antigo, e a espera numa linha alterada terminaria em `40001` (seção "Nível de
  isolamento e retry").
- **Advisory locks por motorista/veículo.** Equivalentes aos locks de linha, mas
  fora do modelo de dados e com chave derivada (hash). Os locks de linha já
  existem de graça.
- **Alocação em colunas de `trips`, com `CHECK (status <> 'cancelled' OR
  driver_registration IS NULL)`.** O banco garantiria a regra da viagem
  cancelada. Mas as exclusion constraints precisariam de colunas anuláveis e de
  um `WHERE status = 'scheduled'`, e o histórico de alocações não teria lugar.
- **Trigger que recusa alocação de viagem cancelada.** Protegeria um caminho
  futuro que esquecesse o lock da viagem. Os locks já garantem a regra nos
  caminhos que existem, e o trigger seria mais uma peça escondida no banco.
- **Rejeitar a alocação de viagem já partida.** Mais seguro contra erro de
  digitação, mas impediria correções retroativas. Fica registrada como ambiguidade.

## Consequências

- Alocações que disputam o mesmo motorista ou veículo são serializadas. Para o
  volume de um despachante, isso é irrelevante.
- Um deadlock ou uma falha de serialização passageira não chega ao cliente:
  a transação se repete até 3 vezes. Uma disputa que persiste vira `500`.
- O descanso depende da disciplina dos locks: um código novo que grave em
  `trip_allocations` sem travar o motorista pode violá-lo, porque o banco só
  garante a sobreposição.
- O motorista anterior de uma substituição não é travado. Apagar a alocação dele
  só reduz conflitos, então isso é seguro.
