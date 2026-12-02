// Package ui implementa o modelo Bubble Tea do kanban.
// Regra: nenhuma I/O dentro de Update — alterações pedem um SaveMsg e o main
// (ou os testes) decide o que fazer com ele.
package ui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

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

// Largura mínima de uma coluna antes de o quadro rolar na horizontal, e o
// espaço em branco entre colunas vizinhas.
const (
	minLaneW = 16
	laneGap  = 1
)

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
	cards     [][]store.Card // cópia dos cards de cada coluna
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
	tiDesc     textinput.Model
	field      int // 0 = título, 1 = descrição (só no editor de card)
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

	// reload relê o quadro do banco para o polling; nil desliga (testes e
	// uso sem persistência).
	reload func() (*store.Board, error)
}

// SaveResultMsg devolve ao Model o desfecho de uma gravação. Version é a
// versão gravada no banco; o Model a adota para não recarregar a própria
// escrita no polling.
type SaveResultMsg struct {
	Err     error
	Version int64
}

// reloadInterval é o período do polling por escritas externas (CLI).
const reloadInterval = time.Second

// pollTickMsg dispara uma consulta ao banco; quem responde é um Cmd (fora do
// Update), mantendo a regra de nenhuma I/O dentro do Update.
type pollTickMsg struct{}

// ReloadMsg traz o quadro relido do banco. Board pode ser nil em caso de erro.
type ReloadMsg struct {
	Board *store.Board
	Err   error
}

func New(board *store.Board) Model {
	ti := textinput.New()
	ti.CharLimit = 120
	ti.Prompt = "" // o textinput já traz "> " de fábrica; aqui não queremos prompt

	td := textinput.New()
	td.CharLimit = 280
	td.Prompt = ""

	return Model{
		Board: board,
		mode:  modeBrowse, editingIdx: -1,
		scroll:      make([]int, len(board.Columns)),
		ramp:        columnRamp(len(board.Columns)),
		ti:          ti,
		tiDesc:      td,
		width:       80,
		visibleRows: 18,
	}
}

func (m Model) Init() tea.Cmd { return m.poll() }

// WithReload liga o polling de escritas externas (CLI). A função é chamada
// dentro de um Cmd, nunca no Update.
func (m Model) WithReload(fn func() (*store.Board, error)) Model {
	m.reload = fn
	return m
}

func (m Model) poll() tea.Cmd {
	if m.reload == nil {
		return nil
	}
	return tea.Tick(reloadInterval, func(time.Time) tea.Msg { return pollTickMsg{} })
}

func (m Model) cards(c int) []store.Card { return m.Board.Columns[c].Cards }

// doneCol diz se a coluna é a última do quadro. Card na última coluna é
// concluído por posição — não existe mais flag manual.
func (m Model) doneCol(i int) bool { return i == len(m.Board.Columns)-1 }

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

// applyReload troca o quadro pelo estado relido do banco, preservando o
// cursor pelo título do card focado. Undo/redo são descartados: os snapshots
// apontam para um quadro que não existe mais.
func (m *Model) applyReload(b *store.Board) {
	if len(b.Columns) == 0 {
		return
	}
	focused := ""
	if m.col >= 0 && m.col < len(m.Board.Columns) {
		cards := m.Board.Columns[m.col].Cards
		if m.card >= 0 && m.card < len(cards) {
			focused = cards[m.card].Title
		}
	}
	m.Board = b
	m.undo, m.redo = nil, nil
	m.dirty = false
	m.drag = nil
	m.col = min(max(m.col, 0), len(b.Columns)-1)
	m.card = 0
	if focused != "" {
		for i, c := range b.Columns[m.col].Cards {
			if c.Title == focused {
				m.card = i
				break
			}
		}
	}
	m.clampCard()
	if len(m.scroll) != len(b.Columns) {
		m.scroll = make([]int, len(b.Columns))
	}
	m.ramp = columnRamp(len(b.Columns))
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

// titleTaken diz se outro card do quadro já usa o título. skipCol/skipIdx
// ignoram o próprio card em edição (renomear sem mudar o título).
func (m Model) titleTaken(title string, skipCol, skipIdx int) bool {
	for ci, c := range m.Board.Columns {
		for ki, card := range c.Cards {
			if ci == skipCol && ki == skipIdx {
				continue
			}
			if card.Title == title {
				return true
			}
		}
	}
	return false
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
			if msg.Version > 0 {
				m.Board.Version = msg.Version
			}
		}
		return m, nil

	case pollTickMsg:
		cmds := []tea.Cmd{m.poll()}
		if m.reload != nil {
			reload := m.reload
			cmds = append(cmds, func() tea.Msg {
				b, err := reload()
				return ReloadMsg{Board: b, Err: err}
			})
		}
		return m, tea.Batch(cmds...)

	case ReloadMsg:
		if msg.Err != nil || msg.Board == nil || msg.Board.ID != m.Board.ID {
			return m, nil // erro transitório: o próximo tick tenta de novo
		}
		if m.dirty || (m.mode != modeBrowse && m.mode != modeHelp) {
			return m, nil // escrita local ou editor aberto: não atropela
		}
		if msg.Board.Version == m.Board.Version {
			return m, nil
		}
		m.applyReload(msg.Board)
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		// -4: cabeçalho, duas linhas em branco e rodapé do View. Abaixo de
		// 3 linhas de quadro o View degrada para um aviso (sem lanes).
		m.visibleRows = max(msg.Height-4, 1)
		m.syncScroll()
		return m, nil

	case tea.MouseMsg:
		if m.mode != modeBrowse {
			m.drag = nil
			return m, nil // editor, ajuda e confirmação não usam mouse
		}
		next, cmd := m.updateMouse(msg)
		if mm, ok := next.(Model); ok {
			mm.syncScroll()
			return mm, cmd
		}
		return next, cmd

	case tea.KeyMsg:
		next, cmd := m.handleKey(msg)
		if mm, ok := next.(Model); ok {
			mm.syncScroll()
			return mm, cmd
		}
		return next, cmd
	}
	return m, nil
}

// handleKey despacha a tecla para o modo atual.
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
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

// syncScroll grava no scroll da coluna focada o topo que o render desenhou.
// Sem isso, o próximo movimento recomputaria a janela a partir de um valor
// antigo e a lista pularia em vez de o seletor andar dentro dela.
func (m *Model) syncScroll() {
	if m.mode != modeBrowse && m.mode != modeConfirmDelete {
		return // editor/ajuda desenham a coluna sem foco
	}
	i := m.col
	if i < 0 || i >= len(m.Board.Columns) {
		return
	}
	n := len(m.cards(i))
	if n == 0 {
		m.scroll[i] = 0
		return
	}
	area := m.laneArea()
	if area <= 0 {
		return
	}
	laneW, _, _ := m.laneLayout()
	focused := min(max(m.card, 0), n-1)
	heights := m.cardHeights(i, laneW, area, focused)
	top, _, _ := cardWindow(heights, area, focused, m.scroll[i])
	m.scroll[i] = top
}

// laneHeight é a altura total (com bordas) de cada coluna.
func (m Model) laneHeight() int { return max(m.visibleRows, 3) }

// tooSmall indica que a janela não comporta nem uma coluna; o View troca o
// quadro por um aviso de uma linha em vez de vazar da tela.
func (m Model) tooSmall() bool { return m.visibleRows < 3 }

// laneArea é quantas linhas de cards cabem dentro de uma coluna.
func (m Model) laneArea() int {
	h := m.laneHeight()
	if h >= 7 {
		return h - 4 // bordas + cabeçalho + régua
	}
	if h > 3 {
		return h - 3 // bordas + cabeçalho
	}
	return 0
}

// laneLayout decide a largura das colunas e quais aparecem lado a lado.
// Quando não cabem todas na largura da janela, a viewport rola na horizontal
// e first é o índice da primeira coluna visível (sempre contém a focada).
func (m Model) laneLayout() (laneW, first, vis int) {
	n := len(m.Board.Columns)
	total := max(m.width, 8)
	if n <= 1 {
		return total, 0, max(n, 1)
	}
	if n*minLaneW+(n-1)*laneGap <= total {
		return (total - (n-1)*laneGap) / n, 0, n
	}
	vis = min(max((total+laneGap)/(minLaneW+laneGap), 1), n)
	laneW = max((total-(vis-1)*laneGap)/vis, 4)
	first = min(max(m.col-vis/2, 0), n-vis)
	return laneW, first, vis
}

// cardTextWidth é a largura útil de texto dentro de uma caixa de card.
func cardTextWidth(laneW int, boxed bool) int {
	if boxed {
		return max(laneW-8, 1) // borda+padding da lane (4) + borda+padding da caixa (4)
	}
	return max(laneW-4, 1)
}

// cardText devolve as linhas de título e descrição de um card. Fora de foco
// só o título, numa linha; focado, quebra em até maxLines linhas.
func cardText(c store.Card, w, maxLines int, focused bool) (title, desc []string) {
	w = max(w, 1)
	if !focused {
		return []string{ellipsize(c.Title, w)}, nil
	}
	maxLines = max(maxLines, 1)
	title = wrapLines(c.Title, w, min(2, maxLines))
	if rest := maxLines - len(title); rest > 0 && strings.TrimSpace(c.Description) != "" {
		desc = wrapLines(c.Description, w, rest)
	}
	if len(title) == 0 && len(desc) == 0 {
		title = []string{ellipsize(c.Title, w)}
	}
	return title, desc
}

// cardSlot mapeia uma caixa renderizada para o índice do card e a faixa de
// linhas relativa ao topo da área de cards (0-based).
type cardSlot struct {
	idx, top, height int
}

// cardMetrics devolve a largura útil do texto e quantas linhas de conteúdo o
// card focado pode ocupar para a área disponível.
func cardMetrics(laneW, area int) (w, maxContent int, boxed bool) {
	boxed = area >= 3
	w = cardTextWidth(laneW, boxed)
	maxContent = 1
	if boxed {
		maxContent = min(max(area-2, 1), 5)
	}
	return w, maxContent, boxed
}

// cardHeights devolve a altura renderizada de cada card da coluna i.
// focused < 0 desenha todos na forma não focada.
func (m Model) cardHeights(i, laneW, area, focused int) []int {
	cards := m.cards(i)
	w, maxContent, boxed := cardMetrics(laneW, area)
	heights := make([]int, len(cards))
	for j := range cards {
		if !boxed {
			heights[j] = 1
			continue
		}
		title, desc := cardText(cards[j], w, maxContent, j == focused)
		heights[j] = 2 + len(title) + len(desc) // bordas da caixa
	}
	return heights
}

// cardWindow aplica o scroll e devolve o intervalo [top, end) visível e as
// linhas usadas. O card focado fica sempre à vista; a janela é preenchida
// para trás quando sobra espaço, para não deixar cards escondidos nem a
// coluna pela metade.
func cardWindow(heights []int, area, focused, scroll int) (top, end, used int) {
	if len(heights) == 0 || area <= 0 {
		return 0, 0, 0
	}
	top = min(max(scroll, 0), len(heights)-1)
	if focused >= 0 {
		if top > focused {
			top = focused
		}
		for top < focused {
			used = 0
			for k := top; k <= focused; k++ {
				used += heights[k]
			}
			if used <= area {
				break
			}
			top++
		}
	}

	end, used = top, 0
	for end < len(heights) && used+heights[end] <= area {
		used += heights[end]
		end++
	}
	for top > 0 && end == len(heights) && used+heights[top-1] <= area {
		top--
		used += heights[top]
	}
	return top, end, used
}

// laneCards monta a área de cards da coluna i. Devolve os slots (para o
// hit-test do mouse), as linhas já estilizadas — sem preencher o resto da
// área — e se sobrou card fora da janela.
func (m Model) laneCards(i, laneW, area int) ([]cardSlot, []string, bool) {
	cards := m.cards(i)
	if area <= 0 || len(cards) == 0 {
		return nil, nil, false
	}
	w, maxContent, boxed := cardMetrics(laneW, area)
	active := i == m.col && (m.mode == modeBrowse || m.mode == modeConfirmDelete)
	done := m.doneCol(i)
	focused := -1
	if active && len(cards) > 0 {
		focused = min(max(m.card, 0), len(cards)-1)
	}

	heights := m.cardHeights(i, laneW, area, focused)
	top, end, used := cardWindow(heights, area, focused, m.scroll[i])

	slots := make([]cardSlot, 0, end-top)
	lines := make([]string, 0, used)
	y := 0
	for j := top; j < end; j++ {
		if boxed {
			block := m.renderCard(i, j, w, maxContent, j == focused, done)
			slots = append(slots, cardSlot{idx: j, top: y, height: heights[j]})
			lines = append(lines, block...)
		} else {
			slots = append(slots, cardSlot{idx: j, top: y, height: 1})
			lines = append(lines, m.renderCompact(i, j, w, j == focused, done))
		}
		y += heights[j]
	}
	return slots, lines, top > 0 || end < len(cards)
}

// renderCard desenha um card como caixa: título (e descrição, se focado).
func (m Model) renderCard(i, j, w, maxContent int, focused, done bool) []string {
	c := m.cards(i)[j]
	title, desc := cardText(c, w, maxContent, focused)
	text := make([]string, 0, len(title)+len(desc))
	for _, t := range title {
		switch {
		case done:
			text = append(text, cardDone.Render(t))
		case focused:
			text = append(text, cardTitleFocus.Render(t))
		default:
			text = append(text, t)
		}
	}
	for _, t := range desc {
		if done {
			text = append(text, cardDone.Render(t))
		} else {
			text = append(text, cardDesc.Render(t))
		}
	}
	if len(text) == 0 {
		text = []string{""}
	}

	border := lipgloss.RoundedBorder()
	borderColor := cardBorderColor
	if focused {
		border = lipgloss.ThickBorder()
		borderColor = m.laneColor(i)
	}
	style := lipgloss.NewStyle().
		Border(border).
		BorderForeground(borderColor).
		Padding(0, 1).
		Width(max(w+2, 4))
	return strings.Split(style.Render(strings.Join(text, "\n")), "\n")
}

// renderCompact é o card de uma linha usado quando a janela é baixa demais
// para desenhar caixas (área < 3 linhas).
func (m Model) renderCompact(i, j, w int, focused, done bool) string {
	c := m.cards(i)[j]
	prefix := "  "
	if focused {
		prefix = "▸ "
	}
	txt := ellipsize(c.Title, max(w-2, 1))
	switch {
	case done:
		txt = cardDone.Render(txt)
	case focused:
		txt = cardTitleFocus.Render(txt)
	}
	return prefix + txt
}

// laneView desenha uma coluna com cabeçalho, régua e cards em caixas.
func (m Model) laneView(i, laneW int) string {
	h := m.laneHeight()
	area := m.laneArea()
	inner := max(laneW-4, 1)
	col := m.Board.Columns[i]
	active := i == m.col && (m.mode == modeBrowse || m.mode == modeConfirmDelete)
	headStyle := lipgloss.NewStyle().Bold(true).Foreground(m.laneColor(i))

	_, cardLines, hidden := m.laneCards(i, laneW, area)
	suffix := fmt.Sprintf(" (%d)", len(col.Cards))
	if hidden {
		suffix += " ↕"
	}
	head := truncate(col.Title, max(inner-ansi.StringWidth(suffix), 1)) + suffix
	if ansi.StringWidth(head) > inner {
		head = truncate(head, inner)
	}
	lines := []string{headStyle.Render(truncate(head, inner))}
	if h >= 7 {
		lines = append(lines, dim.Render(strings.Repeat("─", inner)))
	}

	if len(col.Cards) == 0 && area > 0 {
		cardLines = []string{dim.Render(" (vazio)")}
	}
	for len(cardLines) < area {
		cardLines = append(cardLines, "")
	}
	if len(cardLines) > area {
		cardLines = cardLines[:area]
	}
	lines = append(lines, cardLines...)

	style := m.laneStyle(i, active)
	if m.drag != nil && m.drag.overCol == i && !active {
		style = dragOverStyle // lane alvo do arrasto
	}
	return style.Width(laneW - 2).Height(h - 2).Render(strings.Join(lines, "\n"))
}

type hitKind int

const (
	hitNone hitKind = iota
	hitLane         // corpo/bordas da lane, mas fora de um card
	hitCard
)

// mouseTarget mapeia (x, y) — 0-based, como o parser SGR do Bubble Tea — em
// (coluna, índice do card, tipo de alvo). Colunas ficam lado a lado: x decide
// a coluna, y decide a caixa (a mesma geometria de laneCards).
func (m Model) mouseTarget(x, y int) (col, idx int, kind hitKind) {
	if m.tooSmall() {
		return 0, 0, hitNone
	}
	h := m.laneHeight()
	laneW, first, vis := m.laneLayout()
	width := vis*(laneW+laneGap) - laneGap
	if x < 0 || y < 2 || y >= 2+h || x >= width {
		return 0, 0, hitNone
	}

	step := laneW + laneGap
	p := x / step
	off := x - p*step
	if p >= vis || off >= laneW {
		return 0, 0, hitNone // intervalo entre colunas
	}
	i := first + p
	if i >= len(m.Board.Columns) {
		return 0, 0, hitNone
	}

	rel := y - 2
	areaTop := 2 // borda + cabeçalho
	if h >= 7 {
		areaTop = 3 // borda + cabeçalho + régua
	}
	if rel < areaTop {
		return i, 0, hitLane
	}
	ay := rel - areaTop
	slots, _, _ := m.laneCards(i, laneW, m.laneArea())
	for _, s := range slots {
		if ay >= s.top && ay < s.top+s.height {
			return i, s.idx, hitCard
		}
	}
	return i, 0, hitLane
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
		delta := 1
		if msg.Button == tea.MouseButtonWheelUp {
			delta = -1
		}
		if col == m.col && len(m.cards(col)) > 0 {
			// Roda sobre a coluna focada move o cursor; renderização mantém
			// o card focado visível sem estado extra de scroll.
			m.card = min(max(m.card+delta, 0), len(m.cards(col))-1)
			return m, nil
		}
		// Parte do topo efetivamente desenhado (a janela pode ter sido
		// preenchida para trás) para a roda não emperrar no fim da lista.
		laneW, _, _ := m.laneLayout()
		area := m.laneArea()
		heights := m.cardHeights(col, laneW, area, -1)
		top, _, _ := cardWindow(heights, area, -1, m.scroll[col])
		m.scroll[col] = min(max(top+delta, 0), max(len(m.Board.Columns[col].Cards)-1, 0))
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
	case "r":
		m.mode = modeRenameColumn
		m.ti.SetValue(m.Board.Columns[m.col].Title)
		m.editErr = ""
		m.field = 0
		m.tiDesc.Blur()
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
		m.openEditor("", "")
		return m, nil
	case "enter":
		cards := m.cards(m.col)
		if len(cards) == 0 {
			return m, nil
		}
		m.mode = modeEdit
		m.editingIdx = m.card
		m.openEditor(cards[m.card].Title, cards[m.card].Description)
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
		return m.changed()
	}
	return m, nil
}

// openEditor posiciona os dois campos e foca o título.
func (m *Model) openEditor(title, desc string) {
	m.field = 0
	m.editErr = ""
	m.ti.SetValue(title)
	m.ti.CursorEnd()
	m.tiDesc.SetValue(desc)
	m.tiDesc.Blur()
	m.ti.Focus()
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

// updateEditor trata teclas enquanto um título/descrição ou nome de coluna
// está sendo digitado. Enter confirma (trim; título vazio = descarta), Esc
// cancela sem tocar no board, Tab alterna título/descrição, qualquer outra
// tecla vai para o campo focado — por isso letras nunca colidem com atalhos.
func (m Model) updateEditor(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	closeEditor := func() Model {
		m.ti.Blur()
		m.tiDesc.Blur()
		m.mode = modeBrowse
		m.editingIdx = -1
		m.editErr = ""
		return m
	}
	switch msg.String() {
	case "esc":
		return closeEditor(), nil
	case "tab", "shift+tab":
		if m.mode == modeRenameColumn {
			return m, nil
		}
		if m.field == 0 {
			m.field = 1
			m.ti.Blur()
			m.tiDesc.Focus()
		} else {
			m.field = 0
			m.tiDesc.Blur()
			m.ti.Focus()
		}
		return m, nil
	case "enter":
		title := strings.TrimSpace(m.ti.Value())
		desc := strings.TrimSpace(m.tiDesc.Value())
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
			if m.titleTaken(title, -1, -1) {
				m.editErr = "título já existe no quadro"
				return m, nil
			}
			m.pushUndo()
			c.Cards = append(c.Cards, store.Card{Title: title, Description: desc})
			m.card = len(c.Cards) - 1
		case m.mode == modeEdit:
			if m.editingIdx < 0 || m.editingIdx >= len(c.Cards) {
				return closeEditor(), nil
			}
			card := &c.Cards[m.editingIdx]
			if card.Title == title && card.Description == desc {
				return closeEditor(), nil // nada mudou: sem undo nem save
			}
			if m.titleTaken(title, m.col, m.editingIdx) {
				m.editErr = "título já existe no quadro"
				return m, nil
			}
			m.pushUndo()
			card.Title = title
			card.Description = desc
			m.card = m.editingIdx
		default:
			return closeEditor(), nil
		}
		return closeEditor().changed()
	}
	var cmd tea.Cmd
	if m.mode != modeRenameColumn && m.field == 1 {
		m.tiDesc, cmd = m.tiDesc.Update(msg)
	} else {
		m.ti, cmd = m.ti.Update(msg)
	}
	return m, cmd
}

// ---- estilos ----
var (
	dragOverStyle = lipgloss.NewStyle().
			Border(lipgloss.ThickBorder()).
			BorderForeground(lipgloss.Color("#e9c46a")). // accent quente: alvo do arrasto, distinto do ramp frio
			Padding(0, 1)
	brand          = lipgloss.NewStyle().Bold(true).Foreground(brandColor)
	cardTitleFocus = lipgloss.NewStyle().Bold(true)
	cardDesc       = lipgloss.NewStyle().Faint(true)
	cardDone       = lipgloss.NewStyle().Strikethrough(true).StrikethroughSpaces(true).Faint(true)
	dim            = lipgloss.NewStyle().Faint(true)
	warn           = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	confirm        = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	confirmB       = confirm.Bold(true)
)

// cardBorderColor é a borda discreta dos cards fora de foco.
var cardBorderColor = lipgloss.Color("#4a5568")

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

// ellipsize é truncate com nome próprio para textos sem estilo.
func ellipsize(s string, w int) string { return truncate(s, w) }

// wrapLines quebra o texto em até maxLines linhas de largura w; a última
// linha ganha "…" quando sobrou texto de fora.
func wrapLines(s string, w, maxLines int) []string {
	s = strings.TrimSpace(s)
	if s == "" || w <= 0 || maxLines <= 0 {
		return nil
	}
	lines := strings.Split(ansi.Wrap(s, w, ""), "\n")
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		if w <= 1 {
			lines[maxLines-1] = "…"
		} else {
			last := ansi.Truncate(lines[maxLines-1], w-1, "")
			lines[maxLines-1] = last + "…"
		}
	}
	return lines
}

// footer lista SÓ as teclas válidas agora (atalho morto treina o usuário a
// ignorar a legenda).
func (m Model) footer() string {
	w := max(m.width, 8)
	if m.SaveErr != nil {
		return warn.Render(truncate("FALHOU SALVAR: "+m.SaveErr.Error()+" — alterações não estão no disco", w))
	}
	switch m.mode {
	case modeNew, modeEdit:
		line := dim.Render(truncate("Tab alterna campo · Enter confirma · Esc cancela", w))
		if m.editErr != "" {
			line += " " + warn.Render(truncate(m.editErr, w))
		}
		return line
	case modeRenameColumn:
		line := dim.Render(truncate("Enter confirma · Esc cancela", w))
		if m.editErr != "" {
			line += " " + warn.Render(truncate(m.editErr, w))
		}
		return line
	case modeHelp:
		help := "←→ coluna · ↑↓ card · Enter editar · n novo · d apagar (dd) · J/K reordenar · r renomear coluna"
		if n := len(m.Board.Columns); n > 1 {
			help += fmt.Sprintf(" · 1-%d mover p/ coluna", n)
		}
		help += " · última coluna conclui · u desfazer · Ctrl+Y refazer · ? fechar"
		return dim.Render(truncate(help, w))
	case modeConfirmDelete:
		return confirmB.Render(truncate(fmt.Sprintf("Apagar %q? d confirma · qualquer outra tecla cancela", truncate(m.cards(m.col)[m.card].Title, 40)), w))
	}
	parts := []string{"←→ coluna", "↑↓ card", "n novo", "r renomear", "q sair"}
	if len(m.cards(m.col)) > 0 {
		parts = append([]string{"Enter editar", "d apagar", "J/K mover dentro"}, parts...)
	}
	if len(m.undo) > 0 {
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

// editorView desenha o editor como caixa central, em vez de espremer dois
// inputs dentro de uma coluna estreita.
func (m Model) editorView() string {
	w := max(m.width, 8)
	label := lipgloss.NewStyle().Faint(true)
	boxW := min(max(w-2, 8), 64)
	inner := max(boxW-4, 1)
	inputW := max(inner-2, 1)

	title := "Novo card"
	switch m.mode {
	case modeEdit:
		title = "Editar card"
	case modeRenameColumn:
		title = "Renomear coluna"
	}
	m.ti.Width = inputW
	lines := []string{
		brand.Render(truncate(title, inner)),
		"",
		label.Render(truncate("Título", inner)),
		" " + m.ti.View(),
	}
	if m.mode != modeRenameColumn {
		m.tiDesc.Width = inputW
		lines = append(lines, "",
			label.Render(truncate("Descrição (opcional)", inner)),
			" "+m.tiDesc.View())
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(brandColor).
		Padding(0, 1).
		Width(boxW - 2).
		Render(strings.Join(lines, "\n"))
	return lipgloss.PlaceHorizontal(w, lipgloss.Center, box)
}

func (m Model) View() string {
	w := max(m.width, 8)
	name := truncate(m.Board.Name, max(w-24, 8))
	head := fmt.Sprintf("%s · %s · %s", brand.Render("kanban"), name, dim.Render("? ajuda"))
	head = truncate(head, w)
	if m.mode == modeNew || m.mode == modeEdit || m.mode == modeRenameColumn {
		return head + "\n\n" + m.editorView() + "\n\n" + m.footer() + "\n"
	}
	if m.tooSmall() {
		return head + "\n" + dim.Render(truncate("janela pequena — aumente o terminal", w)) + "\n" + m.footer() + "\n"
	}

	laneW, first, vis := m.laneLayout()
	lanes := make([]string, 0, vis)
	for p := 0; p < vis; p++ {
		i := first + p
		if i >= len(m.Board.Columns) {
			break
		}
		lane := m.laneView(i, laneW)
		if p < vis-1 && i+1 < len(m.Board.Columns) {
			// espaço entre colunas, alinhado com laneLayout
			lane = strings.ReplaceAll(lane, "\n", " \n") + " "
		}
		lanes = append(lanes, lane)
	}
	board := lipgloss.JoinHorizontal(lipgloss.Top, lanes...)
	return head + "\n\n" + board + "\n\n" + m.footer() + "\n"
}
