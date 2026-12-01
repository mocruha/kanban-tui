// Package ui implementa o modelo Bubble Tea do kanban.
// Regra: nenhuma I/O dentro de Update — alterações pedem um SaveMsg e o main
// (ou os testes) decide o que fazer com ele.
package ui

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"kanban/internal/store"
)

type editMode int

const (
	modeBrowse editMode = iota
	modeNew
	modeEdit
	modeRenameColumn
	modeConfirmDelete
	modeHelp
)

// maxUndo limita a pilha de desfazer; cada entrada é um snapshot do quadro.
const maxUndo = 50

// SaveMsg é emitido quando o board mudou e precisa ser gravado. Quem roda o
// programa (main ou teste) decide como gravar.
type SaveMsg struct {
	Board *store.Board
}

// saveDst recebe cada SaveMsg direto do Update — o Bubble Tea 1.3 não expõe
// ao main os Cmds devolvidos pelo Update, então main registra aqui o caminho
// até o seu gravador (via SetSaveDst). Fica atrás de atomic porque é escrito
// por outra goroutine que a do Update.
var saveDst atomic.Pointer[func(SaveMsg)]

// SetSaveDst registra o destino das gravações (nil desliga).
func SetSaveDst(dst func(SaveMsg)) {
	if dst == nil {
		saveDst.Store(nil)
		return
	}
	saveDst.Store(&dst)
}

type snapshot struct {
	cards     [][]store.Card // cópia dos cards de cada coluna (inclui Done)
	titles    []string       // títulos das colunas (undo de rename)
	col, card int
}

type Model struct {
	Board *store.Board

	col    int   // coluna selecionada, 0..len(Columns)-1
	card   int   // índice do card focado dentro da coluna
	scroll []int // topo da janela visível de cada coluna

	mode       editMode
	editingIdx int // card em edição (índice); -1 quando é card novo
	ti         textinput.Model
	// editErr é a mensagem de rejeição do editor (ex.: renomear para um
	// título já usado); esvazia ao fechar o editor.
	editErr string

	undo []snapshot
	redo []snapshot

	// drag é o arrasto de card em curso com o mouse (nil quando parado).
	drag *dragState

	// dirty indica uma alteração ainda não gravada; SaveErr é o último erro
	// de gravação reportado de volta pelo main (via SaveResultMsg).
	dirty bool
	// Changed fica true desde a primeira alteração da sessão. Serve para
	// o main detectar que o estado final ainda precisa de gravação.
	Changed bool
	SaveErr error

	width       int
	visibleRows int // linhas disponíveis p/ o quadro (sem cabeçalho/rodapé)

	// ramp: cor sequencial (clara→escura) de cada lane, indexada por coluna.
	ramp []lipgloss.Color
}

// SaveResultMsg devolve ao Model o desfecho de uma gravação.
type SaveResultMsg struct {
	Err error
}

func New(board *store.Board) Model {
	ti := textinput.New()
	ti.CharLimit = 120
	ti.Prompt = "" // o textinput já traz "> " de fábrica; aqui não queremos prompt
	return Model{
		Board: board,
		mode:  modeBrowse, editingIdx: -1,
		scroll:      make([]int, len(board.Columns)),
		ramp:        columnRamp(len(board.Columns)),
		ti:          ti,
		width:       80,
		visibleRows: 18,
	}
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) cards(c int) []store.Card { return m.Board.Columns[c].Cards }

// clampCard ajusta o cursor quando a coluna mudou ou perdeu cards.
func (m *Model) clampCard() {
	n := len(m.cards(m.col))
	if n == 0 {
		m.card = 0
		return
	}
	if m.card >= n {
		m.card = n - 1
	}
}

// clampCardIn limita o cursor à coluna c (usada ao restaurar snapshots).
func (m *Model) clampCardIn(c int) {
	n := len(m.cards(c))
	if n == 0 {
		m.card = 0
	} else {
		m.card = min(m.card, n-1)
	}
}

// snapshot copia o estado atual do quadro + cursor para a pilha de undo.
func (m *Model) snapshot() snapshot {
	cards := make([][]store.Card, len(m.Board.Columns))
	titles := make([]string, len(m.Board.Columns))
	for i, c := range m.Board.Columns {
		cards[i] = append([]store.Card{}, c.Cards...)
		titles[i] = c.Title
	}
	return snapshot{cards: cards, titles: titles, col: m.col, card: m.card}
}

// pushUndo grava o estado ANTES da próxima alteração e limpa o redo.
func (m *Model) pushUndo() {
	m.undo = append(m.undo, m.snapshot())
	if len(m.undo) > maxUndo {
		m.undo = m.undo[len(m.undo)-maxUndo:]
	}
	m.redo = nil
}

// restore aplica um snapshot ao board.
func (m *Model) restore(s snapshot) {
	for i := range m.Board.Columns {
		if i < len(s.cards) {
			m.Board.Columns[i].Cards = append([]store.Card{}, s.cards[i]...)
			if s.titles != nil {
				m.Board.Columns[i].Title = s.titles[i]
			}
		}
	}
	m.col = min(max(s.col, 0), len(m.Board.Columns)-1)
	m.card = s.card
	m.clampCard()
}

// undoStep desfaz a última alteração; devolve false se não havia nada.
func (m *Model) undoStep() bool {
	if n := len(m.undo); n > 0 {
		after := m.snapshot()
		s := m.undo[n-1]
		m.undo = m.undo[:n-1]
		m.redo = append(m.redo, after)
		m.restore(s)
		return true
	}
	return false
}

// redoStep refaz a última alteração desfeita.
func (m *Model) redoStep() bool {
	if n := len(m.redo); n > 0 {
		after := m.snapshot()
		s := m.redo[n-1]
		m.redo = m.redo[:n-1]
		m.undo = append(m.undo, after)
		m.restore(s)
		return true
	}
	return false
}

// changed marca o quadro como sujo e pede a gravação.
func (m Model) changed() (tea.Model, tea.Cmd) {
	m.dirty = true
	m.Changed = true
	msg := SaveMsg{Board: m.Board}
	if sink := saveDst.Load(); sink != nil {
		(*sink)(msg)
	}
	return m, func() tea.Msg { return msg }
}

// insertCard insere c na posição idx da coluna col e leva o cursor junto.
func (m *Model) insertCard(col, idx int, c store.Card) {
	dst := &m.Board.Columns[col]
	idx = min(max(idx, 0), len(dst.Cards))
	dst.Cards = append(dst.Cards, store.Card{})
	copy(dst.Cards[idx+1:], dst.Cards[idx:])
	dst.Cards[idx] = c
	m.col, m.card = col, idx
}

// moveCard move o card focado para a posição pos (0..len) da coluna target.
func (m *Model) moveCard(target, pos int) {
	if target < 0 || target >= len(m.Board.Columns) {
		return
	}
	src := &m.Board.Columns[m.col]
	if m.card >= len(src.Cards) {
		return
	}
	if target == m.col && pos == m.card {
		return
	}
	card := src.Cards[m.card]
	src.Cards = append(src.Cards[:m.card], src.Cards[m.card+1:]...)
	m.insertCard(target, pos, card)
}

// moveFocusedToColumn manda o card para o fim da coluna target; a coluna
// atual reordenada fica intocada.
func (m *Model) moveFocusedToColumn(target int) {
	if target == m.col || target < 0 || target >= len(m.Board.Columns) {
		return
	}
	m.moveCard(target, len(m.Board.Columns[target].Cards))
}

// shiftCard reordena o card focado em delta posições dentro da coluna.
// Nos extremos não faz nada (a ação não tem efeito).
func (m *Model) shiftCard(delta int) bool {
	n := len(m.cards(m.col))
	if m.card+delta < 0 || m.card+delta >= n {
		return false
	}
	m.moveCard(m.col, m.card+delta)
	return true
}

// deleteCard remove o card focado.
func (m *Model) deleteCard() bool {
	c := &m.Board.Columns[m.col]
	if m.card >= len(c.Cards) {
		return false
	}
	c.Cards = append(c.Cards[:m.card], c.Cards[m.card+1:]...)
	m.clampCard()
	return true
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case SaveResultMsg:
		m.SaveErr = msg.Err
		if msg.Err == nil {
			m.dirty = false
		}
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		// -4: cabeçalho, duas linhas em branco e rodapé do View.
		m.visibleRows = max(msg.Height-4, 8)
		return m, nil

	case tea.MouseMsg:
		if m.mode != modeBrowse {
			m.drag = nil
			return m, nil // editor, ajuda e confirmação não usam mouse
		}
		return m.updateMouse(msg)

	case tea.KeyMsg:
		if m.mode == modeConfirmDelete {
			return m.updateConfirmDelete(msg)
		}
		if m.mode == modeHelp {
			m.mode = modeBrowse // qualquer tecla fecha a ajuda
			return m, nil
		}
		if m.mode != modeBrowse {
			return m.updateEditor(msg)
		}
		return m.updateBrowse(msg)
	}
	return m, nil
}

// laneBudget é quantas linhas de corpo cabem em cada lane (todas têm o mesmo
// orçamento no layout empilhado).
func (m Model) laneBudget() int {
	n := len(m.Board.Columns)
	// Cada lane ocupa 3 linhas fixas (borda topo, cabeçalho, borda base) mais
	// o corpo; as lanes são separadas por 1 quebra de linha cada.
	return max((m.visibleRows-(n-1)-3*n)/max(n, 1), 1)
}

// laneBody espelha a geometria de laneView sem renderizar: devolve o topo da
// janela de cards, quantos cards aparecem e quantas linhas o corpo ocupa.
// O hit-test do mouse usa isto — nunca duplica a matemática do render.
func (m Model) laneBody(i, budget int) (top, shown, bodyLines int) {
	col := m.Board.Columns[i]
	if (m.mode != modeBrowse && i == m.col) || len(col.Cards) == 0 {
		return 0, 0, 1 // linha do editor ou "(vazio)"
	}
	active := m.col == i && (m.mode == modeBrowse || m.mode == modeConfirmDelete)
	vis := budget
	if len(col.Cards) > budget {
		vis = max(budget-1, 1) // uma linha vira o indicador ↕
	}
	focus := m.card
	if !active {
		focus = m.scroll[i]
	}
	top = window(m.scroll[i], vis, focus, len(col.Cards))
	shown = min(len(col.Cards)-top, vis)
	bodyLines = shown
	if hidden := len(col.Cards) - (top + shown); hidden > 0 {
		bodyLines++
	}
	return top, shown, bodyLines
}

type hitKind int

const (
	hitNone hitKind = iota
	hitLane         // corpo/bordas da lane, mas fora de um card
	hitCard
)

// mouseTarget mapeia (x, y) — 0-based, como o parser SGR do Bubble Tea — em
// (coluna, índice do card, tipo de alvo). As lanes ocupam a linha toda
// (w+2 células) e são empilhadas: a coluna é decidida pela linha y.
func (m Model) mouseTarget(x, y int) (col, idx int, kind hitKind) {
	w := max(m.width, 30)
	if x < 0 || x > w+1 || y < 0 {
		return 0, 0, hitNone
	}
	budget := m.laneBudget()
	y0 := 2 // header do app + linha em branco
	for i := range m.Board.Columns {
		top, shown, bodyLines := m.laneBody(i, budget)
		rel := y - y0
		if rel < 0 {
			return 0, 0, hitNone // cabeçalho do app
		}
		if rel < bodyLines+3 {
			if rel >= 2 && rel < 2+shown {
				return i, top + rel - 2, hitCard
			}
			return i, 0, hitLane
		}
		y0 += bodyLines + 4 // corpo + 3 fixas + linha separadora
	}
	return 0, 0, hitNone // abaixo do quadro
}

// dragState rastreia um arrasto em curso: origem do card e coluna sob o
// cursor (para o destaque de alvo).
type dragState struct {
	srcCol, srcCard, overCol int
}

func (m Model) updateMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	// MouseMsg (v1.3) não tem IsWheel(); wheel chega como "press" com estes botões.
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		if m.drag != nil {
			return m, nil
		}
		col, _, kind := m.mouseTarget(msg.X, msg.Y)
		if kind == hitNone {
			return m, nil
		}
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.scroll[col] = max(m.scroll[col]-1, 0)
		case tea.MouseButtonWheelDown:
			m.scroll[col] = min(m.scroll[col]+1, max(len(m.Board.Columns[col].Cards)-1, 0))
		}
		return m, nil
	}

	switch msg.Action {
	case tea.MouseActionPress:
		if msg.Button != tea.MouseButtonLeft {
			return m, nil
		}
		col, idx, kind := m.mouseTarget(msg.X, msg.Y)
		switch kind {
		case hitCard:
			m.col, m.card = col, idx
			m.clampCard()
			m.drag = &dragState{srcCol: col, srcCard: m.card, overCol: col}
		case hitLane:
			m.col = col
			m.clampCard()
		case hitNone:
			// fora do quadro: nada
		}
		return m, nil

	case tea.MouseActionMotion:
		if m.drag == nil {
			return m, nil
		}
		col, _, kind := m.mouseTarget(msg.X, msg.Y)
		d := *m.drag // cópia: Model é valor; nunca mutar através do ponteiro compartilhado
		d.overCol = -1
		if kind != hitNone {
			d.overCol = col
		}
		m.drag = &d
		return m, nil

	case tea.MouseActionRelease:
		if m.drag == nil {
			return m, nil
		}
		drag := m.drag
		m.drag = nil
		if msg.Button != tea.MouseButtonLeft {
			return m, nil
		}
		col, idx, kind := m.mouseTarget(msg.X, msg.Y)
		if kind == hitNone {
			return m, nil // solto fora: cancela sem mover
		}
		// hitLane (incl. cabeçalho da lane) = fim da lista; hitCard = antes
		// do card sob o cursor.
		pos := len(m.Board.Columns[col].Cards)
		if kind == hitCard {
			pos = idx
		}
		if col == drag.srcCol {
			pos = min(pos, len(m.Board.Columns[col].Cards)-1)
			if pos == drag.srcCard {
				return m, nil // no mesmo lugar: nada a gravar
			}
		}
		m.col, m.card = drag.srcCol, drag.srcCard
		m.clampCard()
		m.pushUndo()
		m.moveCard(col, pos)
		m.scroll[col] = window(m.scroll[col], max(m.laneBudget()-1, 1), pos, len(m.cards(col)))
		return m.changed()
	}
	return m, nil
}

// columnForDigit mapeia 1..6 para colunas configuradas por índice fixo.
// Cor atual/vazia = no-op.
func (m Model) columnForDigit(d byte) (int, bool) {
	target := int(d - '1')
	if target == m.col || target >= len(m.Board.Columns) || len(m.cards(m.col)) == 0 {
		return 0, false
	}
	return target, true
}

func (m Model) updateBrowse(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "esc", "ctrl+c":
		return m, tea.Quit
	case "left":
		m.col = max(m.col-1, 0)
		m.clampCard()
	case "right":
		m.col = min(m.col+1, len(m.Board.Columns)-1)
		m.clampCard()
	case "up":
		m.card = max(m.card-1, 0)
	case "down":
		if n := len(m.cards(m.col)); n > 0 {
			m.card = min(m.card+1, n-1)
		}
	case "J", "K":
		delta := 1
		if msg.String() == "K" {
			delta = -1
		}
		m.pushUndo()
		if !m.shiftCard(delta) {
			m.undo = m.undo[:len(m.undo)-1] // nos extremos não altera: sem undo/save
			return m, nil
		}
		return m.changed()
	case "d":
		if len(m.cards(m.col)) == 0 {
			return m, nil
		}
		m.mode = modeConfirmDelete
		return m, nil
	case "x": // conclui/devolve o card focado (toggle explícito por coluna)
		c := &m.Board.Columns[m.col]
		if len(c.Cards) == 0 {
			return m, nil
		}
		m.pushUndo()
		c.Cards[m.card].Done = !c.Cards[m.card].Done
		return m.changed()
	case "r":
		m.mode = modeRenameColumn
		m.ti.SetValue(m.Board.Columns[m.col].Title)
		m.editErr = ""
		m.ti.CursorEnd()
		m.ti.Focus()
		return m, nil
	case "u", "ctrl+z":
		if m.undoStep() {
			return m.changed()
		}
	case "ctrl+y":
		if m.redoStep() {
			return m.changed()
		}
	case "?":
		m.mode = modeHelp
		return m, nil
	case "n":
		m.mode = modeNew
		m.editingIdx = -1
		m.ti.SetValue("")
		m.ti.Focus()
		return m, nil
	case "enter":
		cards := m.cards(m.col)
		if len(cards) == 0 {
			return m, nil
		}
		m.mode = modeEdit
		m.editingIdx = m.card
		m.ti.SetValue(cards[m.card].Title)
		m.ti.CursorEnd()
		m.ti.Focus()
		return m, nil
	}
	// Dígitos 1..6 movem o card para a coluna correspondente (limite do
	// store). Colunas além da 6ª não existem; a navegação é ←→.
	if s := msg.String(); len(s) == 1 && s[0] >= '1' && s[0] <= '9' {
		target, ok := m.columnForDigit(s[0])
		if !ok {
			return m, nil
		}
		m.pushUndo()
		m.moveFocusedToColumn(target)
		m.scroll[target] = max(len(m.Board.Columns[target].Cards)-1, 0) // fim da lista: card novo à vista
		return m.changed()
	}
	return m, nil
}

// updateConfirmDelete: d de novo apaga, qualquer outra tecla cancela.
func (m Model) updateConfirmDelete(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.mode = modeBrowse
	if msg.String() != "d" {
		return m, nil
	}
	m.pushUndo()
	if !m.deleteCard() {
		m.undo = m.undo[:len(m.undo)-1]
		return m, nil
	}
	return m.changed()
}

// updateEditor trata teclas enquanto um título ou nome de coluna está sendo
// digitado. Enter confirma (trim; vazio = descarta), Esc cancela sem tocar o
// board, qualquer outra tecla vai para o textinput — por isso letras nunca
// colidem com atalhos aqui.
func (m Model) updateEditor(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	closeEditor := func() Model {
		m.ti.Blur()
		m.mode = modeBrowse
		m.editingIdx = -1
		m.editErr = ""
		return m
	}
	switch msg.String() {
	case "esc":
		return closeEditor(), nil
	case "enter":
		title := strings.TrimSpace(m.ti.Value())
		if m.mode == modeRenameColumn {
			col := &m.Board.Columns[m.col]
			switch {
			case title == "":
				return closeEditor(), nil // sem título novo: só fecha
			case title == col.Title:
				return closeEditor(), nil // nada mudou: sem undo nem save
			}
			for i, c := range m.Board.Columns {
				if i != m.col && c.Title == title {
					m.editErr = "título já existe em outra coluna"
					return m, nil // editor fica aberto
				}
			}
			m.pushUndo()
			col.Title = title
			return closeEditor().changed()
		}
		c := &m.Board.Columns[m.col]
		switch {
		case title == "":
			return closeEditor(), nil
		case m.mode == modeNew:
			m.pushUndo()
			c.Cards = append(c.Cards, store.Card{Title: title})
			m.card = len(c.Cards) - 1
		case m.mode == modeEdit:
			if m.editingIdx < 0 || m.editingIdx >= len(c.Cards) {
				return closeEditor(), nil
			}
			if c.Cards[m.editingIdx].Title == title {
				return closeEditor(), nil // nada mudou: sem undo nem save
			}
			m.pushUndo()
			c.Cards[m.editingIdx].Title = title // preserva .Done
			m.card = m.editingIdx
		default:
			return closeEditor(), nil
		}
		return closeEditor().changed()
	default:
		var cmd tea.Cmd
		m.ti, cmd = m.ti.Update(msg)
		return m, cmd
	}
}

// ---- estilos ----
var (
	dragOverStyle = lipgloss.NewStyle().
			Border(lipgloss.ThickBorder()).
			BorderForeground(lipgloss.Color("#e9c46a")). // accent quente: alvo do arrasto, distinto do ramp frio
			Padding(0, 1)
	brand    = lipgloss.NewStyle().Bold(true).Foreground(brandColor)
	cardDone = lipgloss.NewStyle().Strikethrough(true).StrikethroughSpaces(true).Faint(true)
	dim      = lipgloss.NewStyle().Faint(true)
	warn     = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	confirm  = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	confirmB = confirm.Bold(true)
)

// truncate corta pela LARGURA EM CÉLULAS, ANSI-aware: títulos chegam
// estilizados (strike, cor do ramp) e runewidth contaria bytes de escape —
// a coluna inteira desalinharia. Acentos pt-BR ocupam 1, emoji/CJK 2.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

// window devolve [top, top+n) que contenha idx, dentro de [0, total).
func window(top, n, idx, total int) int {
	n = max(n, 1)
	if idx < top {
		top = idx
	}
	if idx >= top+n {
		top = idx - n + 1
	}
	return min(max(top, 0), max(total-n, 0))
}

// laneView desenha uma coluna como uma faixa de largura total, com os cards
// empilhados um por linha (título por extenso, sem colunas lado a lado).
// budget é quantas linhas de corpo cabem nesta lane.
func (m Model) laneView(i, w, budget int) string {
	col := m.Board.Columns[i]
	active := i == m.col && (m.mode == modeBrowse || m.mode == modeConfirmDelete)
	content := w - 4
	laneCol := m.laneColor(i)
	headStyle := lipgloss.NewStyle().Bold(true).Foreground(laneCol)
	focusStyle := lipgloss.NewStyle().Bold(true).Foreground(laneCol)

	lines := []string{headStyle.Render(truncate(fmt.Sprintf("%s (%d)", col.Title, len(col.Cards)), content))}
	switch {
	case m.mode != modeBrowse && i == m.col:
		m.ti.Width = max(content-3, 1)
		lines = append(lines, " ✎ "+m.ti.View())
	case len(col.Cards) == 0:
		lines = append(lines, dim.Render("   (vazio)"))
	default:
		// A geometria da janela de cards vem de laneBody (a mesma que o
		// hit-test do mouse usa).
		top, shown, _ := m.laneBody(i, budget)
		for j := top; j < top+shown; j++ {
			card := col.Cards[j]
			txt := truncate(card.Title, content-3) // " ▸ " custa 3 células
			if card.Done {
				txt = cardDone.Render(txt) // strike + dim: "concluído"
			}
			switch {
			case active && j == m.card && m.drag != nil:
				lines = append(lines, dim.Render(" ▸ "+txt)) // origem do arrasto
			case active && j == m.card:
				lines = append(lines, focusStyle.Render(" ▸ "+txt))
			default:
				lines = append(lines, "   "+txt) // mesmo prefixo de 3 células do foco
			}
		}
		if hidden := len(col.Cards) - (top + shown); hidden > 0 {
			lines = append(lines, dim.Render(fmt.Sprintf("    ↕ %d/%d", top+shown, len(col.Cards))))
		}
	}

	style := m.laneStyle(i, active)
	if m.drag != nil && m.drag.overCol == i && !active {
		style = dragOverStyle // lane alvo do arrasto
	}
	return style.Width(w).Render(strings.Join(lines, "\n"))
}

// footer lista SÓ as teclas válidas agora (atalho morto treina o usuário a
// ignorar a legenda).
func (m Model) footer() string {
	w := max(m.width, 30)
	if m.SaveErr != nil {
		return warn.Render(truncate("FALHOU SALVAR: "+m.SaveErr.Error()+" — alterações não estão no disco", w))
	}
	switch m.mode {
	case modeNew, modeEdit, modeRenameColumn:
		line := dim.Render(truncate("Enter confirma · Esc cancela", w))
		if m.editErr != "" {
			line += " " + warn.Render(truncate(m.editErr, w))
		}
		return line
	case modeHelp:
		help := "←→ coluna · ↑↓ card · Enter editar · n novo · d apagar (dd) · J/K reordenar · x concluir · r renomear coluna"
		if n := len(m.Board.Columns); n > 1 {
			help += fmt.Sprintf(" · 1-%d mover p/ coluna", n)
		}
		help += " · u desfazer · Ctrl+Y refazer · ? fechar"
		return dim.Render(truncate(help, w))
	case modeConfirmDelete:
		return confirmB.Render(truncate(fmt.Sprintf("Apagar %q? d confirma · qualquer outra tecla cancela", truncate(m.cards(m.col)[m.card].Title, 40)), w))
	}
	parts := []string{"←→ coluna", "↑↓ card", "n novo", "r renomear", "q sair"}
	if len(m.cards(m.col)) > 0 {
		parts = append([]string{"Enter editar", "d apagar", "x concluir", "J/K mover dentro"}, parts...)
	}
	if m.undo != nil && len(m.undo) > 0 {
		parts = append(parts, "u desfazer")
	}
	if len(m.redo) > 0 {
		parts = append(parts, "ctrl+y refazer")
	}
	if n := len(m.Board.Columns); n > 1 {
		parts = append(parts, "1-"+fmt.Sprint(n)+" mover para coluna")
	}
	line := dim.Render(truncate(strings.Join(parts, " · "), w))
	if m.dirty {
		line += " " + warn.Render("• alteração não gravada")
	}
	return line
}

func (m Model) View() string {
	w := max(m.width, 30)
	n := len(m.Board.Columns)
	budget := m.laneBudget()
	lanes := make([]string, n)
	for i := range m.Board.Columns {
		lanes[i] = m.laneView(i, w, budget)
	}
	board := strings.Join(lanes, "\n")
	name := truncate(m.Board.Name, max(w-24, 8))
	head := fmt.Sprintf("%s · %s · %s", brand.Render("kanban"), name, dim.Render("? ajuda"))
	return head + "\n\n" + board + "\n\n" + m.footer() + "\n"
}
