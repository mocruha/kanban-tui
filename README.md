# kanban

Quadro Kanban pessoal no terminal (Go + Bubble Tea + Lip Gloss). Vários
quadros num banco SQLite. Cada quadro tem 1–6 colunas lado a lado, na ordem do
fluxo; cada card é uma caixa com título e descrição opcional. As colunas seguem
um gradiente sequencial (mesma matiz, do claro à esquerda ao escuro à direita);
a coluna focada tem borda grossa. O card focado expande título e descrição; os
demais mostram só o título numa linha. Cards na última coluna aparecem tachados
automaticamente. Quando a janela fica estreita, as colunas rolam na horizontal
mantendo a coluna focada à vista; quando fica baixa, a lista de cada coluna
rola sozinha para não vazar da tela. O mouse funciona: arraste cards entre
colunas, clique para focar, roda para rolar (ou mover o cursor na coluna focada).

## Smoke dev-task
Pipeline assíncrono validado em 2026-11-30.

## Instalação
    make install      # compila e instala em ~/local/bin/kanban
    make test         # testes (com -race)
    make vet          # análise estática

Ou, direto: `go build -o kanban .`

## Uso
    kanban                    # menu: lista os quadros, n cria um novo
    kanban teste              # abre "teste"; se não existir, cria (3 colunas)
    kanban --columns 4 teste  # cria "teste" com 4 colunas (1–6)
    kanban --db outro.db      # banco em outro caminho

`kanban nome` com quadro existente é idempotente: abre, e `--columns` é
ignorado. Os dados vivem em `~/.local/share/kanban/kanban.db` (WAL). Se na
primeira abertura existir um `board.json` legado no mesmo diretório e o banco
ainda não tiver quadros, ele é importado como o quadro `board` e renomeado
para `board.json.migrated`.

## Teclas
    ← →        trocar coluna        1 … 6   mover o card p/ coluna
    ↑ ↓        mover cursor         J / K   mover o card dentro da coluna
    Enter      editar card          n       novo card (fim da coluna)
    Tab        alternar título/descrição (no editor)
    r          renomear a coluna    d d     apagar (2× confirma)
    u          desfazer             Ctrl+Y  refazer
    ?          ajuda completa        q/Esc   sair

Mover um card para a última coluna o torna concluído (tachado) na hora; mover
de volta o devolve ao normal. Não existe comando manual de concluir.

Mouse: clicar foca o card/coluna; arrastar um card para outra coluna (ou
reordenar na mesma) move ao soltar — soltar fora do quadro cancela; a roda
rola a lista da coluna sob o cursor (na coluna focada, move o cursor). No menu:
↑↓ seleciona, Enter abre, `n` cria (nome + número de colunas), `q` sai.

Durante a digitação: Enter confirma, Esc cancela, Tab alterna entre título e
descrição, espaço no título é normal. O título é obrigatório; a descrição é
opcional. Renomear para um título que já existe em outra coluna é recusado (o
editor mostra o erro). Ctrl+Z também desfaz; desfazer/refazer cobrem cards,
ordem, descrição e nomes de coluna. A lista rola sozinha para manter o card
focado à vista, e as colunas rolam na horizontal para manter a coluna focada
visível em janelas estreitas.

## Salvamento
Cada alteração é gravada no SQLite na hora (transação; reescrita das colunas
e cards do quadro). Se a gravação falhar, o rodapé mostra o erro e o app
tenta de novo ao sair. Duas instâncias abertas sobre o mesmo quadro: a última
gravação vence (sem backup .bak — o WAL só garante que o arquivo nunca corrompe).

## Formato
Banco SQLite com tabelas `boards` (nome único), `columns` (posição e título
por quadro) e `cards` (posição, título e descrição opcional por coluna). A
ordem de tudo é a das posições. Não existe flag `done`: o card está concluído
quando está na última coluna. Não é mais JSON editável à mão; para inspecionar:
`sqlite3 ~/.local/share/kanban/kanban.db 'SELECT * FROM cards'`. Bancos
antigos ganham a coluna `description` automaticamente ao abrir.
