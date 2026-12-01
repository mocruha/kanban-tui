# kanban

Quadro Kanban pessoal no terminal (Go + Bubble Tea + Lip Gloss). Vários
quadros num banco SQLite. Cada quadro tem 1–6 colunas empilhadas de cima para
baixo, na ordem do fluxo, com os cards de cada coluna um por linha. As lanes
seguem um gradiente sequencial (mesma matiz, do claro no topo ao escuro em
baixo); a coluna focada tem borda grossa; cards concluídos aparecem tachados.
O mouse funciona: arraste cards entre colunas, clique para focar, roda para
rolar a lista.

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
    Enter      editar título        n       novo card (fim da coluna)
    x          concluir/reabrir     r       renomear a coluna
    d d        apagar (2× confirma) u       desfazer
    Ctrl+Y     refazer              ?       ajuda completa
    q/Esc      sair

Mouse: clicar foca o card/coluna; arrastar um card para outra coluna (ou
reordenar na mesma) move ao soltar — soltar fora do quadro cancela; a roda
rola a lista da coluna sob o cursor. No menu: ↑↓ seleciona, Enter abre,
`n` cria (nome + número de colunas), `q` sai.

Durante a digitação: Enter confirma, Esc cancela, espaço no título é normal.
Renomear para um título que já existe em outra coluna é recusado (o editor
mostra o erro). Ctrl+Z também desfaz; desfazer/refazer cobrem cards, ordem,
conclusão e nomes de coluna. A lista rola sozinha para manter o card focado
à vista.

## Salvamento
Cada alteração é gravada no SQLite na hora (transação; reescrita das colunas
e cards do quadro). Se a gravação falhar, o rodapé mostra o erro e o app
tenta de novo ao sair. Duas instâncias abertas sobre o mesmo quadro: a última
gravação vence (sem backup .bak — o WAL só garante que o arquivo nunca corrompe).

## Formato
Banco SQLite com tabelas `boards` (nome único), `columns` (posição e título
por quadro) e `cards` (posição, título e flag `done` por coluna). A ordem de
tudo é a das posições. Não é mais JSON editável à mão; para inspecionar:
`sqlite3 ~/.local/share/kanban/kanban.db 'SELECT * FROM cards'`.
