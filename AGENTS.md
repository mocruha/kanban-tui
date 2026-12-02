# AGENTS.md — kanban-tui

TUI kanban pessoal em Go (Bubble Tea + Lip Gloss), SQLite como storage.

## Comandos
    make test    # go test -race ./...
    make vet

## Antes de dizer "pronto"
1. `make test && make vet` — verde, sem corrida.

## Pegadinhas
- `Update` não faz I/O: gravação sai por `SaveMsg` + `SetSaveDst` (main grava em goroutine ordenada).
- Toda escrita incrementa `boards.version`; a TUI relê via `WithReload`/polling e ignora recarga com `dirty` ou editor aberto. O saver devolve `SaveResultMsg.Version` — não mute `Board.Version` fora do Update (corrida com a goroutine de gravação).
- Coordenadas de `tea.MouseMsg` são 0-based (o parser SGR já subtrai 1).
- Hit-test do mouse espelha `laneView` pelos helpers `laneLayout`/`laneCards`, nunca duplica geometria.
- Colunas ficam lado a lado; `visibleRows` é a altura real do quadro e a viewport rola na horizontal quando as colunas não cabem.
- "Concluído" é derivado da posição: card na última coluna é sempre tachado; não existe flag manual.
- `truncate`/largura usam `x/ansi` (ANSI-aware); `runewidth` conta bytes de escape e desalinha texto estilizado.

## Ações que exigem confirmação
- Apagar/migrar `~/.local/share/kanban/` (dados reais do dono).

## Git
- Branch `<agente>/<tipo>/<resumo>` a partir do HEAD de trabalho; PR via `gh` para main, sem merge.
- O prefixo `<agente>` é `opencode` (o `omp` foi aposentado — não usar).
