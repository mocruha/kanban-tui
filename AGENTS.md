# AGENTS.md — kanban-tui

TUI kanban pessoal em Go (Bubble Tea + Lip Gloss), SQLite como storage.

## Comandos
    make test    # go test -race ./...
    make vet

## Antes de dizer "pronto"
1. `make test && make vet` — verde, sem corrida.

## Pegadinhas
- `Update` não faz I/O: gravação sai por `SaveMsg` + `SetSaveDst` (main grava em goroutine ordenada).
- Coordenadas de `tea.MouseMsg` são 0-based (o parser SGR já subtrai 1).
- Hit-test do mouse espelha `laneView` pelo helper `laneBody`, nunca duplica geometria.
- `truncate`/largura usam `x/ansi` (ANSI-aware); `runewidth` conta bytes de escape e desalinha texto estilizado.

## Ações que exigem confirmação
- Apagar/migrar `~/.local/share/kanban/` (dados reais do dono).

## Git
- Branch `<agente>/<tipo>/<resumo>` a partir do HEAD de trabalho; PR para main, sem merge.
