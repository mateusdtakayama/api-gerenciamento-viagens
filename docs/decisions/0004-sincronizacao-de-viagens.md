# ADR 0004 — Sincronização de viagens (`POST /sync/trips`)

- **Status:** aceita
- **Data:** 2026-12-01

## Contexto

O legado envia lotes de viagens que podem ser reenviados, chegar fora de ordem e
conter itens inválidos. O enunciado exige: não duplicar, não deixar uma versão
antiga sobrescrever uma nova, processar os itens válidos e informar quais falharam.
Também precisamos definir o que acontece quando o legado cancela, reativa ou
reagenda uma viagem, e com a alocação dela.

## Decisão

### Contrato

- A resposta é sempre `200` com `summary` e `results` por item, na ordem do lote
  (`index`). O status de cada item é `created`, `updated`, `unchanged`,
  `ignored_stale` ou `failed`.
- Um item `failed` traz todos os erros em `errors: [{code, message, field}]`. O
  campo `error` é igual a `errors[0]`, para o cliente que lê só o primeiro. A
  validação tem duas fases: primeiro todos os erros de formato; só se o formato
  estiver correto, todos os erros de cadastro e horário (garagem, origem,
  destino, partida, chegada). O intervalo só é checado se a partida e a chegada
  converteram.
- Só o lote inteiro pode ser rejeitado:
  - `400 invalid_json` para corpo malformado, com campo desconhecido ou acima de 1MB;
  - `422 empty_batch` quando `trips` está ausente ou vazio;
  - `422 batch_too_large` acima de 1000 itens.
- A validação é estrita: tamanhos do export (`external_id` ≤ 12, `line_code` e
  `garage_code` ≤ 6), só ASCII imprimível (`0x20`–`0x7E`) nesses três campos,
  sem trim implícito, `origin` ≠
  `destination`, chegada depois da partida em UTC, e terminal e garagem existentes.
  Os terminais vêm dos fusos carregados na subida da API (ADR 0003). As
  garagens são lidas uma vez por lote.

### Idempotência e ordem

- A chave natural é `external_id` (`UNIQUE`). `trips.source_updated_at` guarda o
  `updated_at` da versão gravada.
- Uma versão com o **mesmo** `updated_at` do gravado vira `unchanged`, mesmo que o
  conteúdo seja diferente. Uma versão **mais antiga** vira `ignored_stale`. Nos
  dois casos, nada é gravado. Assim, reenviar o lote é um no-op.
- O `updated_at` é truncado para microssegundos na entrada, que é a precisão do
  `timestamptz`. Sem isso, um valor com nanossegundos ficaria sempre "mais novo"
  que o valor gravado, e um reenvio viraria `updated`. Duas versões que só
  diferem abaixo do microssegundo são a mesma versão.
- Cada item roda em **uma transação própria** (`db.WithTx`, que repete a
  transação em deadlock ou falha de serialização, ADR 0005):
  1. `SELECT … FOR UPDATE` pelo `external_id`;
  2. se a viagem não existe, `INSERT … ON CONFLICT (external_id) DO NOTHING
     RETURNING id`. Se outra transação inseriu primeiro, volta ao passo 1, e o
     lock agora espera;
  3. decide **sob o lock** (`legacysync/domain.Decide`, uma função pura) e só
     então atualiza.

  O lock de linha serializa versões concorrentes da mesma viagem, então o maior
  `updated_at` sempre vence, qualquer que seja a ordem de chegada. Um item que
  falha não afeta os outros.
- Itens repetidos no mesmo lote são aplicados na ordem do array.

### Cancelamento, reativação e alocação

- **O legado é a fonte da verdade.** Uma versão mais nova `scheduled` de uma
  viagem cancelada **reativa** a viagem, mesmo que o cancelamento tenha vindo da
  API do despachante. O item é `updated` com `reactivated: true`. A viagem volta
  sem alocação (situação `P`), e o despachante aloca de novo. Uma versão mais
  nova `cancelled` atualiza os campos. A viagem cancelada nunca é apagada.
- **Cancelamento pelo legado.** A alocação é apagada. O item informa
  `allocation_released: true` e `release_reason.code = trip_cancelled`.
- **Reagendamento.** Se a versão nova muda `departure`, `arrival` (comparados
  como instantes) ou `garage_code` de uma viagem alocada, o sync chama
  `dispatch.Revalidate` na mesma transação, com a viagem já travada:
  - trava o motorista e depois o veículo, a mesma ordem da alocação (ADR 0005);
  - aplica as regras da alocação ao intervalo e à garagem novos: mesma garagem,
    sem sobreposição e com o descanso mínimo (`dispatch/domain.Check`, o mesmo
    `DRIVER_MIN_REST`);
  - se a alocação ainda vale, ela fica. O `UPDATE` da viagem leva o intervalo
    novo para ela pelo `ON UPDATE CASCADE` da FK composta;
  - se não vale, a alocação é apagada **antes** do `UPDATE`. O item informa
    `allocation_released: true` e `release_reason` com o code da regra da
    alocação (`driver_overlap`, `driver_rest_violation`, `vehicle_overlap`,
    `driver_garage_mismatch` ou `vehicle_garage_mismatch`).
- Apagar antes do `UPDATE` evita que o cascade leve um intervalo inválido para
  dentro das exclusion constraints. Uma alocação mantida não viola as
  constraints, porque `Check` rodou com o motorista e o veículo travados.
- Mudanças que não afetam horário, garagem ou situação (por exemplo `line_code`)
  mantêm a alocação sem revalidar.

## Alternativas consideradas

- **Cancelamento terminal** (`scheduled` sobre cancelada falha). Evita
  ressuscitar uma viagem sem alocação, mas impede o legado de corrigir um
  cancelamento feito por engano.
- **Sempre liberar a alocação ao reagendar.** Mais simples, mas o despachante
  realoca à toa quando o motorista e o veículo ainda servem.
- **Revalidar por um evento** (`TripRescheduled`) depois do commit. Desacopla o
  sync do despacho, mas deixa uma janela com uma alocação inválida (ADR 0001).
- **`INSERT … ON CONFLICT DO UPDATE WHERE source_updated_at < EXCLUDED…`** em um
  único comando. É atômico e mais curto, mas não dá espaço para a reativação nem
  para a revalidação da alocação na mesma transação.
- **Uma transação para o lote inteiro.** Um item inválido derrubaria o lote, o que
  contraria o enunciado, e os locks ficariam presos por mais tempo.

## Consequências

- Um lote grande faz uma transação por item. Para até 1000 itens isso é aceitável.
  Acima disso, o caminho seria processamento assíncrono.
- O despachante só realoca uma viagem reagendada quando o motorista ou o veículo
  deixou de servir, e o `release_reason` diz por quê.
- O sync trava motoristas e veículos ao reagendar uma viagem alocada. Ele
  disputa os mesmos locks da alocação, na mesma ordem, então não há deadlock.
- O despachante pode ver voltar uma viagem que ele cancelou, se o legado mandar
  uma versão mais nova com `scheduled`.
- Um `updated_at` igual com conteúdo diferente é descartado (`unchanged`). O
  legado é a fonte da verdade sobre o versionamento.
