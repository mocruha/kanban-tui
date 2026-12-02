package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/lucasb-eyer/go-colorful"
	"github.com/mattn/go-runewidth"
	"github.com/muesli/termenv"

	"kanban/internal/store"
)

// shift transforma a letra em maiúscula como o terminal entrega Shift+letra.
func shift(s string) string { return strings.ToUpper(s) }

func k(s string) tea.Msg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEscape}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "J", "K":
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Alt: false}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
}

// send aplica uma sequência de teclas e devolve o modelo resultante.
func send(t *testing.T, m Model, keys ...string) Model {
	t.Helper()
	var cur tea.Model = m
	for _, key := range keys {
		if len(key) == 1 && key[0] >= 'A' && key[0] <= 'Z' {
			key = shift(key)
		}
		cur, _ = cur.Update(k(key))
	}
	out, ok := cur.(Model)
	if !ok {
		t.Fatal("Update deveria devolver ui.Model por valor")
	}
	return out
}

func newTestModel() Model {
	return New(store.Default())
}

// reloadBoard monta um quadro mínimo com versão própria para os testes de
// recarga externa.
func reloadBoard(version int64, cards ...string) *store.Board {
	cs := make([]store.Card, len(cards))
	for i, title := range cards {
		cs[i] = store.Card{Title: title}
	}
	return &store.Board{
		ID: 1, Name: "dia", Version: version,
		Columns: []store.Column{
			{Title: "A Fazer", Cards: cs},
			{Title: "Fazendo", Cards: []store.Card{}},
		},
	}
}

func TestReloadAppliesAndPreservesCursor(t *testing.T) {
	m := New(reloadBoard(1, "a", "b"))
	m.col, m.card = 0, 1 // focado em "b"

	next, _ := m.Update(ReloadMsg{Board: reloadBoard(2, "a", "b", "c")})
	got := next.(Model)
	if got.Board.Version != 2 || len(got.Board.Columns[0].Cards) != 3 {
		t.Fatalf("quadro deveria ter recarregado: %#v", got.Board)
	}
	if got.col != 0 || got.card != 1 || got.Board.Columns[0].Cards[got.card].Title != "b" {
		t.Fatalf("cursor deveria seguir o título b: col=%d card=%d", got.col, got.card)
	}
}

func TestReloadIgnoredWhenDirtyOrEditing(t *testing.T) {
	cases := map[string]func(*Model){
		"dirty":  func(m *Model) { m.dirty = true },
		"editor": func(m *Model) { m.mode = modeEdit },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			m := New(reloadBoard(1, "a"))
			setup(&m)
			next, _ := m.Update(ReloadMsg{Board: reloadBoard(2, "a", "b")})
			got := next.(Model)
			if got.Board.Version != 1 {
				t.Fatalf("recarga não pode atropelar estado local: versão %d", got.Board.Version)
			}
		})
	}
}

func TestReloadIgnoresSameVersionAndClearsUndo(t *testing.T) {
	m := New(reloadBoard(1, "a"))
	next, _ := m.Update(ReloadMsg{Board: reloadBoard(1, "a", "b")})
	if got := next.(Model); len(got.Board.Columns[0].Cards) != 1 {
		t.Fatal("mesma versão não deve recarregar")
	}

	m.undo = []snapshot{{}}
	next, _ = m.Update(ReloadMsg{Board: reloadBoard(2, "a", "b")})
	if got := next.(Model); len(got.undo) != 0 {
		t.Fatal("recarga externa deve descartar o undo")
	}
}

func TestSaveResultAdoptsVersion(t *testing.T) {
	m := New(reloadBoard(1, "a"))
	next, _ := m.Update(SaveResultMsg{Version: 7})
	if got := next.(Model); got.Board.Version != 7 {
		t.Fatalf("SaveResultMsg deveria adotar a versão gravada: %d", got.Board.Version)
	}
}

func TestPollOnlyWithReloader(t *testing.T) {
	b := reloadBoard(1, "a")
	if New(b).Init() != nil {
		t.Error("sem reloader não deveria pollar")
	}
	if New(b).WithReload(func() (*store.Board, error) { return b, nil }).Init() == nil {
		t.Error("com reloader deveria agendar o primeiro poll")
	}
}

func TestNavigationArrows(t *testing.T) {
	m := newTestModel()
	m = send(t, m, "right") // → troca de lane
	if m.col != 1 {
		t.Errorf("right: queria col 1, obtive %d", m.col)
	}
	m = send(t, m, "left", "left", "left") // clamp à esquerda
	if m.col != 0 {
		t.Errorf("clamp: queria col 0, obtive %d", m.col)
	}
	m = send(t, m, "right", "right", "right") // clamp à direita
	if m.col != 2 {
		t.Errorf("clamp: queria col 2, obtive %d", m.col)
	}
	m = send(t, m, "up", "down") // colunas vazias: card fica 0, sem pânico
	if m.card != 0 {
		t.Errorf("card em coluna vazia deveria ser 0, obtive %d", m.card)
	}
}

func TestWindowSizeMsg(t *testing.T) {
	m := newTestModel()
	cur, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	out := cur.(Model)
	if out.width != 60 {
		t.Errorf("width: queria 60, obtive %d", out.width)
	}
	if out.visibleRows != 20 { // 24 - 4 (cabeçalho/brancos/rodapé)
		t.Errorf("visibleRows: queria 20, obtive %d", out.visibleRows)
	}
}

func seededModel(t *testing.T, col0 ...string) Model {
	t.Helper()
	b := store.Default()
	for _, s := range col0 {
		b.Columns[0].Cards = append(b.Columns[0].Cards, store.Card{Title: s})
	}
	return New(b)
}

func TestMoveCardToColumn(t *testing.T) {
	m := seededModel(t, "a", "b")
	m = send(t, m, "down") // foca "b"
	m = send(t, m, "2")    // move para Fazendo
	if got := m.cards(0); len(got) != 1 || got[0].Title != "a" {
		t.Errorf("A Fazer deveria sobrar [a], obtive %#v", got)
	}
	if got := m.cards(1); len(got) != 1 || got[0].Title != "b" {
		t.Errorf("Fazendo deveria ter [b], obtive %#v", got)
	}
	if m.col != 1 || m.card != 0 {
		t.Errorf("cursor deveria seguir o card p/ (col 1, card 0), obtive (%d,%d)", m.col, m.card)
	}
	m = send(t, m, "2") // reclique o dígito da coluna atual: no-op, não duplica
	if got := m.cards(1); len(got) != 1 {
		t.Errorf("mover p/ a mesma coluna não deveria duplicar: %#v", got)
	}
}

func TestAddCardByTyping(t *testing.T) {
	m := send(t, newTestModel(), "n", "o", "i", "enter") // n abre input; digita "oi"
	if got := m.cards(0); len(got) != 1 || got[0].Title != "oi" {
		t.Errorf("novo card: queria [oi], obtive %#v", got)
	}
	if m.mode != modeBrowse {
		t.Errorf("Enter deveria voltar a browse, modo=%d", m.mode)
	}
	if m.col != 0 || m.card != 0 {
		t.Errorf("cursor deveria apontar p/ o card novo (0,0), obtive (%d,%d)", m.col, m.card)
	}
}

func TestAddCardWithDescriptionViaTab(t *testing.T) {
	m := send(t, newTestModel(), "n")
	m = send(t, m, "t", "i", "t", "u", "l", "o")
	m = send(t, m, "tab")
	m = send(t, m, "d", "e", "s", "c")
	m = send(t, m, "enter")
	got := m.cards(0)
	if len(got) != 1 || got[0].Title != "titulo" || got[0].Description != "desc" {
		t.Fatalf("card com descrição: %#v", got)
	}
	// Reabrir o editor pré-carrega os dois campos.
	m = send(t, m, "enter")
	if m.ti.Value() != "titulo" || m.tiDesc.Value() != "desc" {
		t.Errorf("prefill: título=%q descrição=%q", m.ti.Value(), m.tiDesc.Value())
	}
	m = send(t, m, "esc")
}

func TestAddEmptyTitleDiscarded(t *testing.T) {
	m := send(t, newTestModel(), "n", " ", "enter") // só espaço -> trim -> descarta
	if got := m.cards(0); len(got) != 0 {
		t.Errorf("título vazio não deveria criar card: %#v", got)
	}
}

func TestAddCancelledByEsc(t *testing.T) {
	m := send(t, newTestModel(), "n", "a", "b", "esc")
	if got := m.cards(0); len(got) != 0 {
		t.Errorf("Esc deveria cancelar sem gravar: %#v", got)
	}
	if m.mode != modeBrowse {
		t.Error("Esc no editor deveria voltar a browse")
	}
}

func TestEnterOpensEditorWithPrefilledValue(t *testing.T) {
	m := seededModel(t, "comprar pão")
	m = send(t, m, "enter")
	if m.mode != modeEdit {
		t.Fatalf("Enter sobre card deveria abrir modoEdit")
	}
	if m.ti.Value() != "comprar pão" {
		t.Errorf("input pré-carregado: queria %q, obtive %q", "comprar pão", m.ti.Value())
	}
	if m.editingIdx != 0 {
		t.Errorf("editingIdx deveria ser 0, obtive %d", m.editingIdx)
	}
}

func TestEditCancelledKeepsOriginal(t *testing.T) {
	m := seededModel(t, "antigo")
	m = send(t, m, "enter", "x", "y", "esc") // digita e cancela
	if got := m.cards(0); len(got) != 1 || got[0].Title != "antigo" {
		t.Errorf("Esc na edição deveria preservar o título: %#v", got)
	}
}

func TestCommitEditReplacesInPlace(t *testing.T) {
	m := seededModel(t, "um", "dois", "tres")
	m = send(t, m, "down", "down", "enter") // abre edição de "tres"
	m.ti.SetValue("quatro")
	m = send(t, m, "enter") // confirma
	if got := m.cards(0); len(got) != 3 || got[2].Title != "quatro" {
		t.Errorf("edição in-place: queria [um dois quatro], obtive %#v", got)
	}
	if m.card != 2 {
		t.Errorf("cursor deveria ficar no card editado (2), obtive %d", m.card)
	}
}

func TestCommitNewAppendsAtEnd(t *testing.T) {
	m := seededModel(t, "um")
	m = send(t, m, "n")
	m.ti.SetValue("dois")
	m = send(t, m, "enter")
	if got := m.cards(0); len(got) != 2 || got[1].Title != "dois" || m.card != 1 {
		t.Errorf("novo card vai p/ o fim com cursor: %#v cursor=(%d,%d)", got, m.col, m.card)
	}
}

func TestDeleteCard(t *testing.T) {
	m := seededModel(t, "a", "b", "c")
	m = send(t, m, "down", "down") // foca "c"
	m = send(t, m, "d")
	if m.mode != modeConfirmDelete {
		t.Fatal("'d' deveria pedir confirmação")
	}
	if got := m.cards(0); len(got) != 3 {
		t.Fatalf("nada deveria ser apagado antes da confirmação: %#v", got)
	}
	m = send(t, m, "d") // confirma
	if got := m.cards(0); len(got) != 2 || got[1].Title != "b" {
		t.Errorf("apagar 'c': queria [a b], obtive %#v", got)
	}
	if m.card != 1 {
		t.Errorf("cursor deveria ter feito clamp p/ 1, obtive %d", m.card)
	}
	if len(m.undo) != 1 || m.undo[0].cards[0][2].Title != "c" {
		t.Errorf("undo deveria guardar o estado com 'c', obtive %#v", m.undo)
	}
}

func TestDeleteCancelledByOtherKey(t *testing.T) {
	m := seededModel(t, "a")
	m = send(t, m, "d", "q") // q cancela a confirmação, não sai
	if got := m.cards(0); len(got) != 1 {
		t.Errorf("outra tecla deveria cancelar o apagar: %#v", got)
	}
	if m.mode != modeBrowse {
		t.Errorf("deveria voltar a browse, modo=%d", m.mode)
	}
}

func TestDeleteAsksConfirmationInFooter(t *testing.T) {
	m := seededModel(t, "a")
	view := send(t, m, "d").View()
	if !strings.Contains(view, "Apagar") || !strings.Contains(view, "d confirma") {
		t.Errorf("footer deveria pedir confirmação:\n%s", view)
	}
}

func TestUndoRestoresInPlace(t *testing.T) {
	m := seededModel(t, "a", "b", "c")
	m = send(t, m, "down", "d", "d") // apaga "b"
	m = send(t, m, "u")
	if got := m.cards(0); len(got) != 3 || got[1].Title != "b" {
		t.Errorf("undo deveria reinserir 'b' no índice 1: %#v", got)
	}
	if m.col != 0 || m.card != 1 {
		t.Errorf("cursor deveria ir p/ o card restaurado, obtive (%d,%d)", m.col, m.card)
	}
	m = send(t, m, "u") // segundo u: no-op
	if len(m.cards(0)) != 3 {
		t.Error("undo sem estoque deveria ser no-op")
	}
}

func TestMoveIsUndoable(t *testing.T) {
	m := seededModel(t, "a", "b")
	m = send(t, m, "2") // move "a" para Fazendo
	if got := m.cards(1); len(got) != 1 || got[0].Title != "a" {
		t.Fatalf("mover falhou: %#v", got)
	}
	m = send(t, m, "u")
	if got := m.cards(0); len(got) != 2 || got[0].Title != "a" {
		t.Errorf("undo do mover deveria devolver 'a' ao topo: %#v", got)
	}
	if got := m.cards(1); len(got) != 0 {
		t.Errorf("Fazendo deveria voltar vazia: %#v", got)
	}
}

func TestUndoStackLevels(t *testing.T) {
	m := seededModel(t, "a")
	m = send(t, m, "n")
	m.ti.SetValue("b")
	m = send(t, m, "enter") // cria "b" (segue o cursor)
	m = send(t, m, "n")
	m.ti.SetValue("c")
	m = send(t, m, "enter")  // cria "c"
	m = send(t, m, "d", "d") // apaga "c"
	m = send(t, m, "2")      // move "b" p/ Fazendo
	if got := m.cards(0); len(got) != 1 || got[0].Title != "a" || len(m.cards(1)) != 1 {
		t.Fatalf("estado inesperado: %#v / %#v", got, m.cards(1))
	}
	m = send(t, m, "u", "u") // desfaz o move e o apagar
	if got := m.cards(0); len(got) != 3 || got[1].Title != "b" || got[2].Title != "c" || len(m.cards(1)) != 0 {
		t.Errorf("2 undos deveriam restaurar [a b c] e esvaziar Fazendo: %#v / %#v", got, m.cards(1))
	}
	m = send(t, m, "u") // desfaz a criação de "c"
	if got := m.cards(0); len(got) != 2 || got[1].Title != "b" {
		t.Errorf("3º undo deveria tirar 'c': %#v", got)
	}
	m = send(t, m, "ctrl+y") // refaz a criação de "c"
	if got := m.cards(0); len(got) != 3 || got[2].Title != "c" {
		t.Errorf("redo deveria recriar 'c': %#v", got)
	}
}

func TestUndoThenNewActionClearsRedo(t *testing.T) {
	m := seededModel(t, "a")
	m = send(t, m, "d", "d", "u")
	if len(m.redo) != 1 {
		t.Fatalf("redo deveria ter 1 entrada")
	}
	m = send(t, m, "n")
	m.ti.SetValue("b")
	m = send(t, m, "enter")
	if len(m.redo) != 0 {
		t.Error("nova alteração deveria limpar o redo")
	}
}

func TestFailedSaveReportedInFooter(t *testing.T) {
	m := seededModel(t, "a")
	cur, _ := m.Update(k("d")) // d: pede confirmação
	m = cur.(Model)
	m.dirty = true
	cur, _ = m.Update(SaveResultMsg{Err: errors.New("disco cheio")})
	view := cur.(Model).View()
	if !strings.Contains(view, "FALHOU SALVAR") || !strings.Contains(view, "disco cheio") {
		t.Errorf("footer deveria mostrar o erro de gravação:\n%s", view)
	}
}

func TestDeleteOnEmptyColumnSafe(t *testing.T) {
	m := send(t, newTestModel(), "d") // nenhuma coluna tem card
	if m.mode != modeBrowse || len(m.undo) != 0 {
		t.Error("apagar em coluna vazia deveria ser no-op")
	}
}

func TestViewContents(t *testing.T) {
	m := seededModel(t, "muito longo este título que não cabe na coluna e deve ser cortado")
	m = send(t, m, "n")        // modo editor para checar render do input
	m = send(t, m, "esc")      // volta a browse
	m.ti.SetValue("digitando") // (render do input é coberto em TestViewEditorVisible)
	view := m.View()
	for _, want := range []string{"A Fazer (1)", "Fazendo (0)", "Feito (0)", "mover", "…"} {
		if !strings.Contains(view, want) {
			t.Errorf("View deveria conter %q. View:\n%s", want, view)
		}
	}
	if strings.Contains(view, "u desfazer") {
		t.Errorf("footer não deveria listar 'u' sem undo disponível:\n%s", view)
	}
}

func TestViewEditorVisible(t *testing.T) {
	m := newTestModel()
	m = send(t, m, "n")
	m.ti.SetValue("oi")
	view := m.View()
	if !strings.Contains(view, "oi") || !strings.Contains(view, "Enter confirma") {
		t.Errorf("modo editor deveria mostrar input + dica:\n%s", view)
	}
}

func TestViewRuneSafeTruncation(t *testing.T) {
	// "café" acentuado: truncamento por len() de bytes quebraria o "…".
	b := store.Default()
	b.Columns[0].Cards = []store.Card{{Title: "café ☕ café ☕ café ☕ café ☕ café ☕ café ☕ café ☕ café ☕"}}
	m := New(b)
	m.width = 42 // colunas estreitas -> forçar truncamento
	view := m.View()
	if !strings.Contains(view, "café") || !strings.Contains(view, "…") {
		t.Errorf("truncamento deveria preservar runes e indicar corte:\n%s", view)
	}
	// largura máxima: cada coluna (42-6)/3 = 12 outer -> 3 colunas não passam de 42+2
	for _, line := range strings.Split(view, "\n") {
		if utf8.RuneCountInString(line) > 44 {
			t.Errorf("linha mais larga que o terminal (%d runes): %q", utf8.RuneCountInString(line), line)
		}
	}
}

func TestTruncateCellWidth(t *testing.T) {
	// runes largas (CJK, emoji) ocupam 2 células: cortar por runes estoura a borda.
	for _, s := range []string{"日本語日本語日本語", "🎉🎉🎉🎉🎉🎉🎉🎉", "e\u0301e\u0301e\u0301e\u0301e\u0301"} {
		for w := 1; w <= 8; w++ {
			if got := runewidth.StringWidth(truncate(s, w)); got > w {
				t.Errorf("truncate(%q, %d) = %q tem %d células", s, w, truncate(s, w), got)
			}
		}
	}
}

func TestViewWideCharsFitColumns(t *testing.T) {
	b := store.Default()
	b.Columns[0].Cards = []store.Card{{Title: "日本語のとても長いタイトル"}, {Title: "🎉 festa 🎉 festa 🎉"}}
	b.Columns[1].Cards = []store.Card{{Title: "日本語"}}
	m := New(b)
	m.width = 42
	for _, line := range strings.Split(m.View(), "\n") {
		if w := runewidth.StringWidth(line); w > 44 {
			t.Errorf("linha com %d células (limite 44): %q", w, line)
		}
	}
}

func TestScrollKeepsFocusVisible(t *testing.T) {
	var cards []string
	for i := range 40 {
		cards = append(cards, fmt.Sprintf("card %02d", i))
	}
	m := seededModel(t, cards...)
	cur, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = cur.(Model)
	for range 39 {
		m = send(t, m, "down")
	}
	if m.card != 39 {
		t.Fatalf("cursor deveria estar no último card, obtive %d", m.card)
	}
	view := m.View()
	if !strings.Contains(view, "card 39") {
		t.Errorf("card focado deveria estar visível depois de rolar:\n%s", view)
	}
	if strings.Contains(view, "card 00") {
		t.Errorf("topo da lista deveria ter saído da janela:\n%s", view)
	}
	for range 39 {
		m = send(t, m, "up")
	}
	if !strings.Contains(m.View(), "card 00") {
		t.Errorf("voltar ao topo deveria mostrar o card 00")
	}
}

func TestMoveToMiddleColumnKeepsWindowFilled(t *testing.T) {
	var many []string
	for i := range 8 {
		many = append(many, fmt.Sprintf("m%02d", i))
	}
	m := geomModel(t, []string{"mover"}, many, nil)
	m = send(t, m, "2") // foca "mover" e move para o fim da coluna do meio

	view := m.View()
	if !strings.Contains(view, "mover") {
		t.Fatalf("card movido deveria estar visível:\n%s", view)
	}
	for _, want := range []string{"m04", "m05"} {
		if !strings.Contains(view, want) {
			t.Errorf("card %q caberia na janela e deveria aparecer:\n%s", want, view)
		}
	}
}

func TestArrowAtWindowBottomMovesSelector(t *testing.T) {
	var many []string
	for i := range 8 {
		many = append(many, fmt.Sprintf("m%02d", i))
	}
	m := geomModel(t, []string{"mover"}, many, nil)
	m = send(t, m, "2")
	top := m.scroll[1]

	m = send(t, m, "up")
	if m.card != 7 {
		t.Fatalf("cursor deveria subir para o card 7, obtive %d", m.card)
	}
	if m.scroll[1] != top {
		t.Errorf("a janela não deveria rolar: topo %d -> %d", top, m.scroll[1])
	}
	view := m.View()
	for _, want := range []string{"m04", "m07"} {
		if !strings.Contains(view, want) {
			t.Errorf("card %q deveria continuar visível:\n%s", want, view)
		}
	}
}

func TestReorderWithinColumn(t *testing.T) {
	m := seededModel(t, "a", "b", "c")
	m = send(t, m, "down", "J") // "b" desce
	if got := m.cards(0); got[0].Title != "a" || got[1].Title != "c" || got[2].Title != "b" {
		t.Errorf("J deveria descer 'b': %#v", got)
	}
	if m.card != 2 {
		t.Errorf("cursor deveria acompanhar o card (2), obtive %d", m.card)
	}
	m = send(t, m, "K", "K", "K") // sobe até o topo e para
	if got := m.cards(0); got[0].Title != "b" || got[1].Title != "a" || got[2].Title != "c" {
		t.Errorf("K deveria subir 'b' ao topo (e parar lá): %#v", got)
	}
	if m.card != 0 || len(m.undo) != 3 {
		t.Errorf("cursor=%d undos=%d (o K no topo não altera)", m.card, len(m.undo))
	}
}

func TestMoveToColumnThenReorderKeepsRelativeOrder(t *testing.T) {
	b := store.Default()
	b.Columns[0].Cards = []store.Card{{Title: "a"}, {Title: "b"}}
	b.Columns[1].Cards = []store.Card{{Title: "x"}, {Title: "y"}, {Title: "z"}}
	m := New(b)
	m = send(t, m, "right", "down", "down") // "z" em Fazendo
	m = send(t, m, "1")
	if got := m.cards(0); len(got) != 3 || got[2].Title != "z" {
		t.Errorf("deveria anexar 'z' no fim de A Fazer: %#v", got)
	}
	if m.col != 0 || m.card != 2 {
		t.Errorf("cursor deveria seguir p/ (0,2), obtive (%d,%d)", m.col, m.card)
	}
	if got := m.cards(1); len(got) != 2 || got[0].Title != "x" || got[1].Title != "y" {
		t.Errorf("coluna de origem deveria manter ordem: %#v", got)
	}
}

func TestFourColumnsSupported(t *testing.T) {
	b := &store.Board{Columns: []store.Column{
		{Title: "Backlog", Cards: []store.Card{{Title: "a"}}},
		{Title: "A Fazer", Cards: []store.Card{}},
		{Title: "Fazendo", Cards: []store.Card{}},
		{Title: "Feito", Cards: []store.Card{}},
	}}
	m := New(b)
	m = send(t, m, "4") // dígito 4 move "a" p/ a 4ª coluna
	if got := m.cards(3); len(got) != 1 || got[0].Title != "a" {
		t.Errorf("dígito 4 deveria mover p/ a 4ª coluna: %#v", got)
	}
	if m.col != 3 {
		t.Errorf("cursor deveria ir p/ col 3, obtive %d", m.col)
	}
	// ←→ navega pelas 4 lanes; todas aparecem no View
	m = send(t, m, "left", "left", "left")
	if m.col != 0 {
		t.Errorf("left x3 deveria voltar p/ col 0, obtive %d", m.col)
	}
	m = send(t, m, "right", "right", "right")
	if m.col != 3 {
		t.Errorf("right x3 deveria chegar na col 3, obtive %d", m.col)
	}
	m.width = 200
	view := m.View()
	for _, lane := range []string{"Backlog (0)", "A Fazer (0)", "Fazendo (0)", "Feito (1)"} {
		if !strings.Contains(view, lane) {
			t.Errorf("View deveria mostrar a lane %q:\n%s", lane, view)
		}
	}
	if !strings.Contains(view, "1-4") {
		t.Errorf("footer deveria anunciar 1-4:\n%s", view)
	}
}

func TestFocusedCardVisibleWithIndicator(t *testing.T) {
	var cards []string
	for i := range 20 {
		cards = append(cards, fmt.Sprintf("c%02d", i))
	}
	m := seededModel(t, cards...)
	m.width = 50
	cur, _ := m.Update(tea.WindowSizeMsg{Width: 50, Height: 14}) // budget pequeno por lane
	m = cur.(Model)
	for range 18 {
		m = send(t, m, "down")
	}
	if m.card != 18 {
		t.Fatalf("cursor deveria ser 18, obtive %d", m.card)
	}
	view := m.View()
	if !strings.Contains(view, "c18") {
		t.Errorf("card focado deveria estar visível mesmo com indicador:\n%s", view)
	}
	if !strings.Contains(view, "↕") {
		t.Errorf("lista cortada deveria mostrar o indicador ↕:\n%s", view)
	}
}

func TestNoOpActionsDoNotSave(t *testing.T) {
	m := seededModel(t, "a")
	for _, key := range []string{"1", "up", "K", "left"} {
		if _, cmd := m.Update(k(key)); cmd != nil {
			t.Errorf("%q não altera nada, não deveria pedir save", key)
		}
	}
	if _, cmd := m.Update(k("2")); cmd == nil {
		t.Error("mover deveria pedir save")
	} else if save, ok := cmd().(SaveMsg); !ok || save.Board != m.Board {
		t.Errorf("comando de save deveria emitir ui.SaveMsg do quadro atual, obtive %#v", cmd())
	}
}

func TestRenameColumn(t *testing.T) {
	m := seededModel(t, "a")
	m = send(t, m, "r")
	if m.mode != modeRenameColumn {
		t.Fatalf("r deveria abrir renomear, modo=%d", m.mode)
	}
	if m.ti.Value() != "A Fazer" {
		t.Errorf("input pré-carregado: obtive %q", m.ti.Value())
	}
	m.ti.SetValue("Backlog")
	m = send(t, m, "enter")
	if m.Board.Columns[0].Title != "Backlog" {
		t.Errorf("rename deveria commits: %q", m.Board.Columns[0].Title)
	}
	if m.mode != modeBrowse {
		t.Errorf("enter deveria fechar o editor, modo=%d", m.mode)
	}
	if !strings.Contains(m.View(), "Backlog (1)") {
		t.Errorf("View deveria mostrar o título novo:\n%s", m.View())
	}

	m = send(t, m, "u") // undo restaura o título
	if m.Board.Columns[0].Title != "A Fazer" {
		t.Errorf("undo do rename: queria 'A Fazer', obtive %q", m.Board.Columns[0].Title)
	}

	// duplicado: editor fica aberto com erro, nada muda
	m = send(t, m, "right") // coluna 1 (Fazendo)
	m = send(t, m, "r")
	m.ti.SetValue("A Fazer")
	m = send(t, m, "enter")
	if m.mode != modeRenameColumn {
		t.Errorf("duplicado deveria manter o editor aberto, modo=%d", m.mode)
	}
	if m.editErr == "" {
		t.Error("duplicado deveria setar editErr")
	}
	if m.Board.Columns[1].Title != "Fazendo" {
		t.Errorf("duplicado não deveria renomear: %q", m.Board.Columns[1].Title)
	}
	if !strings.Contains(m.View(), "título já existe") {
		t.Error("footer do editor deveria mostrar o erro")
	}
	m = send(t, m, "esc") // cancela limpo
	if m.editErr != "" || m.mode != modeBrowse {
		t.Error("esc deveria fechar limpando editErr")
	}

	// vazio: fecha sem alterar e sem undo
	m = send(t, m, "r")
	m.ti.SetValue("")
	before := len(m.undo)
	m = send(t, m, "enter")
	if m.Board.Columns[1].Title != "Fazendo" {
		t.Error("título vazio não deveria renomear")
	}
	if len(m.undo) != before {
		t.Error("título vazio não deveria gerar undo")
	}
	if m.mode != modeBrowse {
		t.Error("vazio deveria fechar o editor")
	}

	// igual: nada mudou → sem undo nem save
	m = send(t, m, "r")
	m.ti.SetValue("Fazendo")
	if _, cmd := m.Update(k("enter")); cmd != nil {
		t.Error("rename para o mesmo título não deveria pedir save")
	}
}

func TestLastColumnDoneAutomatically(t *testing.T) {
	// Força ANSI nos estilos para distinguir o texto tachado no View.
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)

	b := store.Default()
	b.Columns[0].Cards = []store.Card{{Title: "a"}}
	m := New(b)
	if m.doneCol(0) {
		t.Fatal("A Fazer não é coluna concluída")
	}
	if !m.doneCol(2) {
		t.Fatal("a última coluna deveria ser concluída")
	}

	m = send(t, m, "3") // move para a última coluna: conclui sozinho
	if m.col != 2 || len(m.cards(2)) != 1 {
		t.Fatalf("card deveria estar em Feito: col=%d %#v", m.col, m.cards(2))
	}
	if !m.doneCol(m.col) {
		t.Fatal("a coluna focada deveria ser a concluída")
	}
	if !strings.Contains(m.View(), cardDone.Render("a")) {
		t.Errorf("card na última coluna deveria renderizar tachado:\n%s", m.View())
	}

	m = send(t, m, "u") // undo devolve o card a A Fazer
	if m.col != 0 || len(m.cards(0)) != 1 {
		t.Fatalf("undo deveria devolver o card: col=%d %#v", m.col, m.cards(0))
	}
	if m.doneCol(m.col) {
		t.Fatal("A Fazer não deveria ser concluída após o undo")
	}
	if strings.Contains(m.View(), cardDone.Render("a")) {
		t.Errorf("fora da última coluna o card não deveria estar tachado:\n%s", m.View())
	}
}

// mouse constrói um tea.MouseMsg (coordenadas 0-based, como o parser SGR entrega).
func mouse(action tea.MouseAction, button tea.MouseButton, x, y int) tea.Msg {
	return tea.MouseMsg{Action: action, Button: button, X: x, Y: y}
}

// geomModel fixa o tamanho da tela para geometria determinística:
// visibleRows = 24-4 = 20; 3 colunas lado a lado → laneW = (80-2)/3 = 26.
// Linhas: 0 cabeçalho, 1 branco, 2 borda da lane, 3 título, 4 régua,
// 5 topo da 1ª caixa, 6 texto, 7 base; a 2ª caixa começa em 8.
func geomModel(t *testing.T, cols ...[]string) Model {
	t.Helper()
	b := store.Default()
	for i, cs := range cols {
		for _, s := range cs {
			b.Columns[i].Cards = append(b.Columns[i].Cards, store.Card{Title: s})
		}
	}
	m := New(b)
	cur, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = cur.(Model)
	if laneW, _, vis := m.laneLayout(); laneW != 26 || vis != 3 {
		t.Fatalf("layout esperado (26, 3), obtive (%d, %d)", laneW, vis)
	}
	return m
}

func TestSmallWindowDoesNotOverflow(t *testing.T) {
	b := store.Default()
	for i := range 8 {
		b.Columns[i%3].Cards = append(b.Columns[i%3].Cards, store.Card{Title: fmt.Sprintf("tarefa %02d", i)})
	}
	for _, sz := range [][2]int{{24, 10}, {20, 7}, {20, 6}, {12, 5}} {
		m := New(b)
		cur, _ := m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m = cur.(Model)
		lines := strings.Split(strings.TrimRight(m.View(), "\n"), "\n")
		if len(lines) > sz[1] {
			t.Errorf("%dx%d: View com %d linhas vazou da tela:\n%s", sz[0], sz[1], len(lines), m.View())
		}
		for _, line := range lines {
			if w := ansi.StringWidth(line); w > sz[0] {
				t.Errorf("%dx%d: linha com %d células: %q", sz[0], sz[1], w, line)
			}
		}
	}
	m := New(b)
	cur, _ := m.Update(tea.WindowSizeMsg{Width: 24, Height: 10})
	m = cur.(Model)
	if !strings.Contains(m.View(), "tarefa") {
		t.Errorf("algum card deveria continuar visível:\n%s", m.View())
	}
}

func TestNarrowColumnsScrollHorizontally(t *testing.T) {
	b := &store.Board{Columns: []store.Column{}}
	for i, title := range store.DefaultTitles(6) {
		col := store.Column{Title: title, Cards: []store.Card{}}
		if i == 5 {
			col.Cards = []store.Card{{Title: "último"}}
		}
		b.Columns = append(b.Columns, col)
	}
	m := New(b)
	m.width = 80
	m.col = 5
	view := m.View()
	if !strings.Contains(view, "Coluna 6 (1)") || !strings.Contains(view, "último") {
		t.Errorf("a coluna focada deveria estar visível no scroll horizontal:\n%s", view)
	}
	if strings.Contains(view, "A Fazer (0)") {
		t.Errorf("colunas fora da viewport não deveriam aparecer:\n%s", view)
	}
}

func TestMouseTargetGeometry(t *testing.T) {
	m := geomModel(t, []string{"a", "b"}, []string{"x"}, nil)
	if col, idx, kind := m.mouseTarget(10, 6); kind != hitCard || col != 0 || idx != 0 {
		t.Errorf("card 'a': queria (0,0,card), obtive (%d,%d,%d)", col, idx, kind)
	}
	if col, idx, kind := m.mouseTarget(10, 9); kind != hitCard || idx != 1 {
		t.Errorf("card 'b': queria (_,1,card), obtive (%d,%d,%d)", col, idx, kind)
	}
	if col, idx, kind := m.mouseTarget(30, 3); kind != hitLane || col != 1 {
		t.Errorf("header da lane 1: queria (1,_,lane), obtive (%d,%d,%d)", col, idx, kind)
	}
	if _, idx, kind := m.mouseTarget(30, 6); kind != hitCard || idx != 0 {
		t.Errorf("card 'x': queria (_,0,card), obtive (%d,%d,%d)", 0, idx, kind)
	}
	if _, _, kind := m.mouseTarget(10, 0); kind != hitNone { // cabeçalho do app
		t.Errorf("y=0 deveria ser hitNone, obtive %d", kind)
	}
	if _, _, kind := m.mouseTarget(10, 100); kind != hitNone { // abaixo do quadro
		t.Errorf("y=100 deveria ser hitNone, obtive %d", kind)
	}
	if _, _, kind := m.mouseTarget(900, 6); kind != hitNone { // fora da largura
		t.Errorf("x grande deveria ser hitNone, obtive %d", kind)
	}
	if _, _, kind := m.mouseTarget(26, 6); kind != hitNone { // corredor entre lanes
		t.Errorf("x no espaço entre colunas deveria ser hitNone, obtive %d", kind)
	}
}

func TestMouseDragMoveAndUndo(t *testing.T) {
	m := geomModel(t, []string{"a", "b"}, []string{"x"}, nil)
	m = send(t, m, "q") // (o send do teste ignora msgs não-chave; mantém estado)
	// press sobre 'b' (lane 0, y=9)
	cur, _ := m.Update(mouse(tea.MouseActionPress, tea.MouseButtonLeft, 10, 9))
	m = cur.(Model)
	if m.drag == nil || m.drag.srcCol != 0 || m.drag.srcCard != 1 {
		t.Fatalf("press deveria iniciar drag: %+v", m.drag)
	}
	// motion até o header da lane 1 (y=3)
	cur, _ = m.Update(mouse(tea.MouseActionMotion, tea.MouseButtonLeft, 30, 3))
	m = cur.(Model)
	if m.drag.overCol != 1 {
		t.Errorf("motion: overCol deveria ser 1, obtive %d", m.drag.overCol)
	}
	// release no cabeçalho da lane 1 (hitLane) → 'b' vai para o fim
	cur, cmd := m.Update(mouse(tea.MouseActionRelease, tea.MouseButtonLeft, 30, 3))
	m = cur.(Model)
	if cmd == nil {
		t.Fatal("drop deveria pedir save")
	}
	if m.drag != nil {
		t.Error("release deveria limpar drag")
	}
	if len(m.cards(0)) != 1 || m.cards(0)[0].Title != "a" {
		t.Errorf("origem: queria [a], obtive %#v", m.cards(0))
	}
	if got := m.cards(1); len(got) != 2 || got[1].Title != "b" {
		t.Errorf("destino: queria [x b], obtive %#v", got)
	}
	// undo desfaz o drag
	m = send(t, m, "u")
	if len(m.cards(0)) != 2 || len(m.cards(1)) != 1 {
		t.Errorf("undo do drag falhou: %#v / %#v", m.cards(0), m.cards(1))
	}
}

func TestMouseDragReleaseOutsideIsNoOp(t *testing.T) {
	m := geomModel(t, []string{"a"}, []string{"x"}, nil)
	cur, _ := m.Update(mouse(tea.MouseActionPress, tea.MouseButtonLeft, 10, 6))
	m = cur.(Model)
	cur, cmd := m.Update(mouse(tea.MouseActionRelease, tea.MouseButtonLeft, 10, 100))
	m = cur.(Model)
	if m.drag != nil {
		t.Error("drag deveria ser limpo no release")
	}
	if cmd != nil {
		t.Error("release fora do quadro não deveria pedir save")
	}
	if len(m.cards(0)) != 1 || len(m.cards(1)) != 1 {
		t.Error("nada deveria ter se movido")
	}
}

func TestMouseDragReorderSameColumn(t *testing.T) {
	m := geomModel(t, []string{"a", "b", "c"}, nil, nil)
	cur, _ := m.Update(mouse(tea.MouseActionPress, tea.MouseButtonLeft, 10, 6)) // 'a'
	m = cur.(Model)
	cur, cmd := m.Update(mouse(tea.MouseActionRelease, tea.MouseButtonLeft, 10, 12)) // texto do 'c'
	m = cur.(Model)
	if cmd == nil {
		t.Fatal("reorder deveria pedir save")
	}
	got := m.cards(0)
	if len(got) != 3 || got[0].Title != "b" || got[1].Title != "c" || got[2].Title != "a" {
		t.Errorf("queria [b c a], obtive %#v", got)
	}
	// soltar em cima do próprio card: no-op
	cur, cmd = m.Update(mouse(tea.MouseActionPress, tea.MouseButtonLeft, 10, 4)) // 'b' (idx 0)
	m = cur.(Model)
	if _, cmd = m.Update(mouse(tea.MouseActionMotion, tea.MouseButtonLeft, 10, 4)); cmd != nil {
		t.Error("motion não deveria pedir save")
	}
	cur, cmd = m.Update(mouse(tea.MouseActionRelease, tea.MouseButtonLeft, 10, 4))
	if cmd != nil {
		t.Error("soltar no mesmo lugar não deveria pedir save")
	}
	_ = cur
}

func TestMouseWheelScrollsNoSave(t *testing.T) {
	var many []string
	for i := range 10 {
		many = append(many, fmt.Sprintf("m%02d", i))
	}
	// Coluna 1 (não focada) rola; a coluna focada move o cursor.
	m := geomModel(t, nil, many, nil)
	cur, cmd := m.Update(mouse(tea.MouseActionPress, tea.MouseButtonWheelDown, 30, 6))
	m = cur.(Model)
	if cmd != nil {
		t.Error("wheel não deveria pedir save")
	}
	if m.scroll[1] != 1 {
		t.Errorf("wheel down deveria rolar p/ baixo, scroll=%d", m.scroll[1])
	}
	cur, _ = m.Update(mouse(tea.MouseActionPress, tea.MouseButtonWheelUp, 30, 6))
	m = cur.(Model)
	if m.scroll[1] != 0 {
		t.Errorf("wheel up deveria voltar, scroll=%d", m.scroll[1])
	}
	// wheel no fim da lista: a janela enche até o topo útil, sem esconder
	// cards anteriores nem deixar buraco, e para de avançar além disso.
	for range 20 {
		cur, _ = m.Update(mouse(tea.MouseActionPress, tea.MouseButtonWheelDown, 30, 6))
		m = cur.(Model)
	}
	view := m.View()
	if !strings.Contains(view, "m09") {
		t.Errorf("último card deveria continuar visível:\n%s", view)
	}
	if !strings.Contains(view, "m05") {
		t.Errorf("roda no fim não deveria esconder os cards que cabem:\n%s", view)
	}

	// Na coluna focada a roda move o cursor (render mantém o foco à vista).
	m.col, m.card = 1, 0
	cur, _ = m.Update(mouse(tea.MouseActionPress, tea.MouseButtonWheelDown, 30, 6))
	m = cur.(Model)
	if m.card != 1 {
		t.Errorf("roda na coluna focada deveria mover o cursor, card=%d", m.card)
	}
}

func TestMouseIgnoredOutsideBrowse(t *testing.T) {
	m := geomModel(t, []string{"a"}, nil, nil)
	m = send(t, m, "n") // modo editor
	cur, cmd := m.Update(mouse(tea.MouseActionPress, tea.MouseButtonLeft, 10, 6))
	m = cur.(Model)
	if cmd != nil || m.drag != nil || m.col != 0 {
		t.Error("mouse deveria ser ignorado no editor")
	}
}

func TestColumnRamp(t *testing.T) {
	for _, n := range []int{1, 3, 6} {
		ramp := columnRamp(n)
		if len(ramp) != n {
			t.Fatalf("n=%d: len(ramp)=%d", n, len(ramp))
		}
		var prevL float64 = -1
		for i, c := range ramp {
			col, err := colorful.Hex(string(c))
			if err != nil {
				t.Fatalf("ramp[%d] não é hex válido: %q", i, c)
			}
			l, _, _ := col.Lab()
			if l > prevL+1e-9 && i > 0 {
				t.Errorf("luminância deveria decrescer com o fluxo: ramp[%d] L=%.2f > ramp[%d] L=%.2f", i, l, i-1, prevL)
			}
			prevL = l
		}
	}
	first := columnRamp(3)[0]
	last := columnRamp(3)[2]
	if first == last {
		t.Error("ramp de 3 colunas deveria ter cores distintas")
	}
}

func TestTruncateANSIAware(t *testing.T) {
	// entrada estilizada que precisa de corte: a saída cabe na largura e não
	// vaza SGR pela metade (ansi.Truncate remove os escapes ao cortar).
	styled := cardDone.Render("concluído comprido")
	got := truncate(styled, 10)
	if w := ansi.StringWidth(got); w > 10 {
		t.Errorf("truncate ANSI: %q tem %d células", got, w)
	}
	// estilizado que cabe passa intacto (runewidth cortaria por bytes de escape).
	short := cardDone.Render("ok")
	if truncate(short, 10) != short {
		t.Errorf("truncate não deveria tocar em texto que cabe: %q", truncate(short, 10))
	}
}

func TestNewCardRejectsDuplicateTitle(t *testing.T) {
	b := &store.Board{Columns: []store.Column{
		{Title: "A Fazer", Cards: []store.Card{{Title: "a"}}},
		{Title: "Feito", Cards: []store.Card{}},
	}}
	m := New(b)
	m.mode = modeNew
	m.editingIdx = -1
	m.openEditor("", "")
	m.ti.SetValue("a")

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got := next.(Model)
	if got.mode != modeNew || got.editErr == "" {
		t.Fatalf("criar título duplicado deveria manter o editor com erro: mode=%v err=%q", got.mode, got.editErr)
	}
	if len(got.Board.Columns[0].Cards) != 1 {
		t.Fatalf("nada deveria ser criado: %#v", got.Board.Columns[0].Cards)
	}
}

func TestEditCardRejectsDuplicateTitle(t *testing.T) {
	b := &store.Board{Columns: []store.Column{
		{Title: "A Fazer", Cards: []store.Card{{Title: "a"}, {Title: "b"}}},
		{Title: "Feito", Cards: []store.Card{}},
	}}
	m := New(b)
	m.col, m.card = 0, 1
	m.mode = modeEdit
	m.editingIdx = 1
	m.openEditor("b", "")
	m.ti.SetValue("a")

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got := next.(Model)
	if got.mode != modeEdit || got.editErr == "" {
		t.Fatalf("renomear para título existente deveria manter o editor com erro: mode=%v err=%q", got.mode, got.editErr)
	}
	if got.Board.Columns[0].Cards[1].Title != "b" {
		t.Fatalf("card não deveria ser renomeado: %#v", got.Board.Columns[0].Cards)
	}
}

func TestViewDoneCardKeepsWidth(t *testing.T) {
	// Uma única coluna (a última) é concluída: o texto tachado continua
	// ocupando exatamente a largura da coluna.
	b := &store.Board{Columns: []store.Column{
		{Title: "Feito", Cards: []store.Card{{Title: "um título bem comprido para cortar"}}},
	}}
	m := New(b)
	m.width = 40
	m.visibleRows = 18
	for _, line := range strings.Split(m.View(), "\n") {
		if w := ansi.StringWidth(line); w > 40 {
			t.Errorf("linha com %d células (limite 40): %q", w, line)
		}
	}
}
