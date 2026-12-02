# kanban

Quadro Kanban pessoal no terminal — Go, Bubble Tea e Lip Gloss, com SQLite como storage.

Um único banco guarda vários quadros. Cada quadro tem de 1 a 6 colunas lado a lado, e cada card é uma caixa com título e descrição opcional. O card na última coluna é considerado concluído e aparece tachado automaticamente.

## Recursos

- **Colunas em gradiente** — mesma matiz, do claro à esquerda ao escuro à direita; a coluna focada ganha borda grossa.
- **Foco expansivo** — só o card focado mostra título e descrição; os demais ocupam uma linha.
- **Adapta à janela** — em terminal estreito as colunas rolam na horizontal mantendo o foco à vista; em terminal baixo cada coluna rola sozinha.
- **Mouse** — arraste cards entre colunas, clique para focar, use a roda para rolar.
- **Desfazer/refazer** — `u`/`Ctrl+Y` cobrem cards, ordem, descrição e nomes de coluna.
- **Salvamento imediato** — cada alteração vai para o SQLite na hora.

## Instalação

```sh
make install    # compila e instala em ~/local/bin/kanban
```

Sem `make`:

```sh
go build -o kanban .
```

Comandos de desenvolvimento:

| Comando | O que faz |
| --- | --- |
| `make build` | compila o binário `kanban` |
| `make test` | roda os testes com `-race` |
| `make vet` | roda a análise estática |
| `make fmt` | formata o código com `gofmt` |
| `make uninstall` | remove o binário instalado |

## Uso

```sh
kanban                    # menu: lista os quadros; n cria um novo
kanban teste              # abre "teste"; se não existir, cria com 3 colunas
kanban --columns 4 teste  # cria "teste" com 4 colunas (1–6)
kanban --db outro.db      # usa outro arquivo SQLite
```

Abrir um quadro existente é idempotente: `kanban teste` apenas abre, e `--columns` é ignorado. `--columns` sem nome de quadro é recusado.

Os dados ficam em `~/.local/share/kanban/kanban.db` (ou em `$XDG_DATA_HOME/kanban/kanban.db`), no modo WAL.

### Migração do formato antigo

Se existir um `board.json` legado no diretório dos dados e o banco ainda não tiver quadros, ele é importado como o quadro `board` e renomeado para `board.json.migrated`. Bancos anteriores à descrição ganham a coluna `description` automaticamente ao abrir.

## Uso headless (agentes)

Subcomandos sem interface, para agentes registrarem e moverem cards:

    kanban --db db ls [--json] [board]
    kanban --db db ensure --titles "A Fazer,Fazendo,Revisão,Feito" 2026-12-02
    kanban --db db add --desc "branch, PR" 2026-12-02 "A Fazer" "opencode · proj: tarefa"
    kanban --db db move 2026-12-02 "opencode · proj: tarefa" Revisão

`ensure` é idempotente e atômico (dois agentes criando o quadro do dia
produzem um só); `add` recusa título repetido no quadro; `move` endereça o
card pelo título e mover para a coluna atual é no-op. Nomes de quadro `ls`,
`ensure`, `add` e `move` são reservados. Toda escrita incrementa a versão do
quadro; uma TUI aberta recarrega escritas externas em ~1 s, desde que não haja
edição local pendente (editor aberto ou alteração não gravada).

## Teclas

### No quadro

| Tecla | Ação |
| --- | --- |
| `←` `→` | trocar de coluna |
| `↑` `↓` | mover o cursor entre cards |
| `Enter` | editar o card focado |
| `n` | novo card no fim da coluna |
| `d` `d` | apagar o card (confirmação em duas teclas) |
| `J` `K` | mover o card dentro da coluna |
| `1` … `6` | mover o card para a coluna indicada |
| `r` | renomear a coluna |
| `u` / `Ctrl+Z` | desfazer |
| `Ctrl+Y` | refazer |
| `?` | ajuda rápida no rodapé (qualquer tecla fecha) |
| `q` / `Esc` | sair |

Mover um card para a última coluna o marca como concluído (tachado) na hora; mover de volta o devolve ao normal. Não existe comando manual de concluir.

### No editor

| Tecla | Ação |
| --- | --- |
| `Enter` | confirmar |
| `Esc` | cancelar |
| `Tab` | alternar entre título e descrição |

O título é obrigatório e a descrição é opcional. No editor de card, espaço no título é texto normal. Criar ou renomear um card para um título já usado no quadro é recusado (o título é a chave usada pela CLI); renomear uma coluna para um título já usado em outra coluna também é recusado. O editor mostra o erro.

### No menu

| Tecla | Ação |
| --- | --- |
| `↑` `↓` | selecionar quadro |
| `Enter` | abrir o quadro selecionado |
| `n` | criar quadro (nome + número de colunas) |
| `q` / `Esc` | sair |

## Mouse

- Clicar foca o card ou a coluna.
- Arrastar um card para outra coluna (ou reordenar na mesma) move ao soltar; soltar fora do quadro cancela.
- A roda rola a lista da coluna sob o cursor; na coluna focada, move o cursor.

## Salvamento

Cada alteração é gravada no SQLite na hora, numa transação que reescreve as colunas e os cards do quadro. Se a gravação falhar, o rodapé mostra o erro e o app tenta de novo ao sair.

Cada gravação incrementa a versão do quadro: uma TUI aberta recarrega quando outra instância ou a CLI grava, a menos que haja edição local pendente. Com duas TUIs editando ao mesmo tempo, a última gravação vence e a outra recarrega em ~1 s. Não há backup `.bak`: o WAL garante que o arquivo não corrompe.

## Formato do banco

Três tabelas:

| Tabela | Conteúdo |
| --- | --- |
| `boards` | quadros, com nome único e versão que cresce a cada gravação |
| `columns` | colunas de cada quadro (posição e título) |
| `cards` | cards de cada coluna (posição, título e descrição opcional) |

A ordem é sempre a das posições. Não existe flag `done`: o card está concluído quando está na última coluna. O banco não é mais JSON editável à mão; para inspecionar:

```sh
sqlite3 ~/.local/share/kanban/kanban.db 'SELECT * FROM cards'
```
