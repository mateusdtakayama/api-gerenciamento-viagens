# ADR 0006 — Ambiguidades do enunciado

- **Status:** aceita
- **Data:** 2026-12-01

## Contexto

O enunciado pede: "Se algum requisito parecer ambíguo, tome uma decisão, registre
no README e siga em frente." As ambiguidades de tempo, sync e alocação já estão
nas ADRs 0003, 0004 e 0005. Esta ADR formaliza as que faltavam: o contrato de
erro comum a todos os endpoints, a escala do dia (`GET
/garages/{code}/daily-schedule`), o export de largura fixa (`GET
/garages/{code}/export`) e os identificadores do cadastro. No fim, uma
tabela-índice numera todas as ambiguidades (`A-01`…) e aponta onde cada uma
está decidida.

## Decisão

### Transversal

1. **Envelope de erro único.** Todo erro de API é JSON
   `{"error":{"code","message"}}`, inclusive no export, que no sucesso devolve
   texto. O `code` é estável e pensado para máquina; a `message` é para humanos.
2. **Uso dos status:**
   - `400`: formato da requisição (JSON malformado, `date` inválida);
   - `404`: só o recurso do path (`trip_not_found`, `garage_not_found`);
   - `409`: conflito com uma regra de negócio (sobreposição, descanso, viagem
     cancelada);
   - `422`: corpo bem formado, mas semanticamente inválido (motorista
     inexistente ou de outra garagem, lote vazio).
3. **`{id}` = `external_id`.** É o único identificador que o legado e o
   despachante conhecem. O `id` interno não é exposto.

### Escala do dia

4. **Horários locais com offset.** `departure` e `arrival` saem em RFC 3339 com
   offset (`2026-12-01T20:00:00-04:00`): a partida no fuso da origem, a chegada
   no fuso do destino. O enunciado pede "horário local"; com o offset, o horário
   continua legível e não perde o instante.
5. **`date` obrigatória e estrita.** `date` ausente, repetida ou fora de
   `AAAA-MM-DD` → `400 invalid_date`. A validação acontece antes do banco, então
   uma data inválida numa garagem inexistente responde `400`, não `404`.
6. **"Situação" = `status` cru + `allocation`.** O JSON expõe `status`
   (`scheduled|cancelled`) e `allocation` (`{driver_registration,
   vehicle_prefix}` ou `null`). O código derivado A/P/C existe só no export, que
   é onde o layout o exige.
7. **Garagem inexistente ≠ garagem vazia.** A primeira responde `404
   garage_not_found`; a segunda, `200` com `trips: []`.
8. **Ordem.** Pelo instante da partida (UTC), com desempate por `external_id`.
   Partidas de fusos diferentes são comparadas como instantes, não pelo horário
   de parede. A mesma ordem define o "ordenadas pela partida" do export.
9. **Fuso que o Go não carrega.** O CHECK do Postgres aceita fusos POSIX
   (`UTC+3`) que `time.LoadLocation` rejeita. A API não sobe com um terminal
   assim (ADR 0003). Se uma viagem tem um terminal fora dos fusos carregados na
   subida, a escala e o export respondem `500` em vez de exibir o horário em UTC
   sem aviso.

A consulta fica no contexto `schedule` (`domain.ParseDate` +
`ForGarageDate`, em [internal/schedule/store.go](../../internal/schedule/store.go))
e é reutilizada pelo export, de modo que os dois endpoints sempre listam as
mesmas viagens.

### Export de largura fixa

10. **`\n` em toda linha, inclusive no rodapé.** O arquivo tem exatamente
    `81 × linhas` bytes. É a leitura literal de "quebra de linha: `\n`" e o
    formato que ferramentas POSIX (`wc -l`, `cut`) esperam.
11. **Nunca truncar.** Um campo que não cabe na largura (ou um contador acima de
    999999) gera erro e `500`, sem corpo parcial. Truncar um `external_id` geraria
    um arquivo válido no layout, mas com dado errado. O sync (ADR 0004) recusa
    campos maiores que a largura, então este erro só aparece com dado gravado por
    fora da API. É defesa em profundidade.
12. **Só ASCII imprimível (`0x20`–`0x7E`) nos alfanuméricos.** Assim, 80
    caracteres são 80 bytes, e um sistema legado que leia por posição de byte não
    se desalinha. Fora disso → `500`. O sync aplica a mesma regra em
    `external_id`, `garage_code` e `line_code`: um item com acento falha com
    `invalid_field` e não chega ao export. Sem essa checagem no sync, um único
    item com acento faria o export da garagem e do dia inteiros responder `500`.
13. **Resposta como arquivo.** `200` com `text/plain; charset=utf-8` e
    `Content-Disposition: attachment;
    filename="escala-{code}-{AAAAMMDD}.txt"`. Os erros continuam em JSON (item 1).
14. **Situação A/P/C.** `cancelled` → `C`, com precedência. Como o cancelamento
    libera a alocação, a viagem cancelada sai com matrícula zerada e prefixo em
    branco. `scheduled` com alocação → `A`; sem alocação → `P`.
15. **Data e hora de geração** vêm do `Clock` injetado, em UTC, como o layout
    pede. Isso torna o arquivo determinístico nos testes (golden file).

### Cadastro e identificadores

16. **Matrícula é texto, comparada exatamente.** `driver_registration` aceita 1
    a 8 dígitos e é chave de texto. `012345` e `12345` seriam dois motoristas
    diferentes, mas os dois sairiam como `00012345` no arquivo, que completa a
    matrícula com zeros à esquerda. O seed não tem esse caso, e o cadastro de
    motoristas fica fora da API.
17. **Códigos sem conversão de maiúscula.** O sync compara `origin`,
    `destination` e `garage_code` exatamente como chegam. `cba` não é `CBA`: o
    item falha com `unknown_terminal` (ou `unknown_garage`).
18. **Matrícula e prefixo são únicos no sistema todo**, não por garagem. São as
    chaves primárias de `drivers` e `vehicles`.
19. **`external_id` é único no sistema todo.** Uma versão nova pode trocar a
    `garage_code` da viagem. A alocação é revalidada com a garagem nova (ADR
    0004).

## Alternativas consideradas

- **Horário local sem offset na escala** (`2026-12-01T20:00:00`). É mais
  próximo do que o legado envia, mas ambíguo para quem consome a API sem a
  tabela de terminais.
- **Expor A/P/C também no JSON.** Seria redundante com `status` + `allocation`
  e criaria um terceiro vocabulário de situação.
- **Truncar campos longos no export.** O layout fecha, mas o dado fica errado em
  silêncio; um `500` explícito é preferível.
- **Sem `\n` após o rodapé.** Também é uma leitura possível do enunciado, mas
  quebra `wc -l` e a concatenação de arquivos.
- **`404` para garagem sem viagens.** Confunde "não existe" com "não há nada
  hoje", e o despachante precisa distinguir os dois.

## Consequências

- O export e a escala compartilham consulta e ordem. Mudar uma muda a outra, e
  isso é intencional.
- Os erros do export (`500` por campo largo ou não ASCII) só aparecem se a
  validação do sync for relaxada ou se houver dado gravado por fora da API.
- Nomes com acento nunca chegam ao arquivo, porque o layout não tem campos de
  nome. Se algum dia tiver, a regra ASCII vai exigir transliteração.

## Índice de ambiguidades

| ID | Ambiguidade | Decisão | Onde |
|----|-------------|---------|------|
| A-01 | Horário local inexistente ou ambíguo (horário de verão) | Rejeita o item (`invalid_local_time`) | ADR 0003 |
| A-02 | Viagem que passa da meia-noite | `departure_local_date` calculada na escrita, no fuso da origem | ADR 0003 |
| A-03 | Terminal com fuso vazio, `Local` ou que o Go não carrega | A API não sobe; o erro cita o terminal | ADR 0003 |
| A-04 | `updated_at` igual (mesmo com conteúdo diferente) | `unchanged`; nada é gravado | ADR 0004 |
| A-05 | `updated_at` mais antigo | `ignored_stale`; nada é gravado | ADR 0004 |
| A-06 | `updated_at` com fração abaixo do microssegundo | Truncado para microssegundos; o reenvio vira `unchanged` | ADR 0004 |
| A-07 | Versão nova `scheduled` de viagem cancelada (pelo legado ou pela API) | Reativa sem alocação (`reactivated: true`); o legado vence | ADR 0004 |
| A-08 | Alocação de viagem reagendada ou trocada de garagem | Revalidada com as regras da alocação; liberada só se deixou de valer (`release_reason`) | ADR 0004 |
| A-09 | Item com vários erros | Todos em `errors[]`; formato primeiro, cadastro e horário depois; `error` = `errors[0]` | ADR 0004 |
| A-10 | Lote vazio ou muito grande | `422 empty_batch` / `422 batch_too_large` (> 1000) | ADR 0004 |
| A-11 | Itens repetidos no mesmo lote | Aplicados na ordem do array | ADR 0004 |
| A-12 | Viagem que chega exatamente quando outra parte | Não sobrepõe (intervalo semiaberto) | ADR 0005 |
| A-13 | Descanso mínimo para o veículo | Não; só o motorista | ADR 0005 |
| A-14 | Alocar viagem que já partiu | Permitido (correção retroativa) | ADR 0005 |
| A-15 | Repetir a mesma alocação / cancelar duas vezes | `200` idempotente | ADR 0005 |
| A-16 | Motorista/veículo de outra garagem | `422 driver_garage_mismatch` / `vehicle_garage_mismatch` | ADR 0005 |
| A-17 | Pedido com problema de cadastro (`422`) e conflito (`409`) ao mesmo tempo | `422`; o conflito nem é consultado | ADR 0005 |
| A-18 | Alocação com vários conflitos | Todos em `violations[]`; `error` = o primeiro | ADR 0005 |
| A-19 | Deadlock ou falha de serialização passageira | A transação se repete até 3 vezes; depois, `500` | ADR 0005 |
| A-20 | Formato de erro e status | Envelope único; 400/404/409/422 | Esta ADR, itens 1–2 |
| A-21 | O que é `{id}` | `external_id` | Esta ADR, item 3 |
| A-22 | Formato do "horário local" na escala | RFC 3339 com offset | Esta ADR, item 4 |
| A-23 | `date` inválida + garagem inexistente | `400` antes de `404` | Esta ADR, item 5 |
| A-24 | "Situação" na escala | `status` cru + `allocation` | Esta ADR, item 6 |
| A-25 | Garagem sem viagens | `200` com `trips: []` | Esta ADR, item 7 |
| A-26 | Ordem e desempate | Instante da partida, depois `external_id` | Esta ADR, item 8 |
| A-27 | `\n` após o rodapé | Sim; arquivo = `81 × linhas` bytes | Esta ADR, item 10 |
| A-28 | Campo maior que a largura | `500`, nunca truncar | Esta ADR, item 11 |
| A-29 | Caracteres fora de ASCII no sync | Item falha com `invalid_field` | ADR 0004 e esta ADR, item 12 |
| A-30 | Caracteres fora de ASCII no export | `500` (só com dado gravado por fora da API) | Esta ADR, item 12 |
| A-31 | Viagem cancelada que estava alocada | `C`, sem motorista/veículo | Esta ADR, item 14 |
| A-32 | Matrícula com zeros à esquerda (`012345` × `12345`) | Texto, comparado exatamente; no arquivo, as duas viram `00012345` | Esta ADR, item 16 |
| A-33 | Código de terminal ou garagem em minúscula | Inválido (`unknown_terminal` / `unknown_garage`) | Esta ADR, item 17 |
| A-34 | Matrícula e prefixo repetidos em garagens diferentes | Não existem: são únicos no sistema todo | Esta ADR, item 18 |
| A-35 | `external_id` repetido em garagens diferentes | Não existe; uma versão nova pode trocar a garagem | Esta ADR, item 19 e ADR 0004 |
