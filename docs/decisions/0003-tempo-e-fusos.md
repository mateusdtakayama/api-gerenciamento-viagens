# ADR 0003 — Tempo e fusos horários

- **Status:** aceita
- **Data:** 2026-12-01

## Contexto

O legado envia `departure` no horário local do terminal de origem e `arrival` no
horário local do terminal de destino, sem offset (`2026-12-01T20:00:00`). Os 6
terminais usam 5 fusos diferentes (`America/Sao_Paulo`, `Fortaleza`, `Cuiaba`,
`Porto_Velho`, `Manaus`). Uma viagem CBA → GYN atravessa fusos e a meia-noite.

As regras que dependem de tempo (sobreposição, descanso, escala do dia, export)
precisam comparar instantes. Já a escala do dia precisa da data local da partida.

## Decisão

1. **Instantes em UTC.** `trips.departure` e `trips.arrival` são `timestamptz`,
   gravados a partir de conversões em Go (`time.Location` do tzdata). O banco nunca
   interpreta um horário local.
2. **Fuso vem do terminal.** A partida é convertida com o fuso da origem e a chegada
   com o fuso do destino. O fuso nunca vem do payload.
3. **Conversão estrita** (`kernel.ToUTC`, em [internal/kernel/localtime.go](../../internal/kernel/localtime.go)):
   - o formato precisa ser exatamente `AAAA-MM-DDThh:mm:ss`. Offset, `Z`, fração
     de segundo e espaços são rejeitados. O `time.Parse` sozinho aceita fração,
     então o resultado é reformatado e comparado com a entrada;
   - um horário **inexistente** (pulado no início do horário de verão) é
     rejeitado com `ErrNonexistentLocalTime`;
   - um horário **ambíguo** (repetido no fim do horário de verão) é rejeitado com
     `ErrAmbiguousLocalTime`.

   O `time.Date` do Go resolveria os dois casos silenciosamente, escolhendo um
   offset. Preferimos falhar o item (`invalid_local_time`) a gravar um instante que
   o legado talvez não quisesse.
4. **`departure_local_date` desnormalizada.** É a data da partida no fuso da
   origem, calculada na escrita (`kernel.LocalDate`) e indexada com
   `garage_code`. A escala do dia filtra por ela, então uma viagem que passa da
   meia-noite aparece no dia da partida sem conversão na leitura.
5. **`updated_at` do legado** é RFC 3339 com offset obrigatório e é comparado como
   instante (normalizado para UTC) em `trips.source_updated_at`.
6. **Fusos carregados na subida.** Depois das migrations, a API lê todos os
   terminais e monta um `kernel.Zones` (código do terminal → `time.Location`).
   O sync, a escala e o export usam esse mesmo `Zones`. Nenhuma requisição lê
   `terminals` nem chama `time.LoadLocation`.
   - A API **não sobe** se um terminal tem fuso vazio, `Local` ou um nome que o
     Go não carrega. O erro cita o terminal. O CHECK da tabela aceita nomes
     que o Go não carrega, como o formato POSIX `UTC+3`. O CHECK já recusa
     `""` e `"Local"`, mas o `kernel.NewZones` recusa os dois também: o
     `time.LoadLocation` aceita os dois sem erro e devolve UTC e o fuso da
     máquina, não o do terminal.
   - No sync, um terminal fora do `Zones` falha o item com `unknown_terminal`.
     Na escala e no export, uma viagem com terminal fora do `Zones` gera
     `500`, nunca um horário no fuso errado.
7. **tzdata embutida.** O `main` importa `time/tzdata`. O Go procura os fusos
   primeiro no sistema e, se não achar, usa a cópia embutida no binário. Então a
   API carrega os fusos em qualquer imagem base.

## Alternativas consideradas

- **Guardar o horário local + fuso e converter na leitura.** Isso empurraria a
  conversão para cada consulta e para as exclusion constraints, que precisam de
  instantes comparáveis.
- **Carregar os fusos a cada requisição.** Um terminal com fuso inválido só
  apareceria quando alguém usasse a API, como um `500`.
- **Aceitar horários ambíguos escolhendo o primeiro offset.** É mais tolerante,
  mas gera um erro silencioso de 1h em alocação e descanso.

## Consequências

- Hoje nenhum dos 5 fusos tem horário de verão (abolido no Brasil em 2019). As
  regras de inexistente e ambíguo só disparam em datas históricas ou se o horário
  de verão voltar. Os testes usam datas de 2018–2019 em `America/Sao_Paulo`.
- Um fuso inválido aparece no deploy, não na primeira requisição.
- Um terminal novo só vale depois de reiniciar a API. Hoje os terminais só
  entram pelas migrations, que rodam antes da carga.
- A tzdata embutida soma cerca de 450 KB ao binário. Se uma regra de fuso mudar
  e o sistema não tiver tzdata, o binário precisa de um rebuild com um Go mais
  novo.
- Se o fuso de um terminal mudar, `departure_local_date` das viagens já gravadas
  não é recalculada.
