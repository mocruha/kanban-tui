package ui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"kanban/internal/store"
)

// stepMenu aplica mensagens ao menu drenando os Cmds devolvidos (o teste faz
// o papel do runtime Bubble Tea; I/O do menu vive dentro dos Cmds).
func stepMenu(t *testing.T, m MenuModel, msgs ...tea.Msg) MenuModel {
	t.Helper()
	var cur tea.Model = m
	for _, msg := range msgs {
		var cmd tea.Cmd
		cur, cmd = cur.Update(msg)
		m = cur.(MenuModel)
		for cmd != nil {
			res := cmd()
			if res == nil {
				break
			}
			cur, cmd = m.Update(res)
			m = cur.(MenuModel)
		}
	}
	return m
}

func menuStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// openedMenu já consumiu o Init (lista carregada).
func openedMenu(t *testing.T, st *store.Store) MenuModel {
	t.Helper()
	m := NewMenu(st)
	initCmd := m.Init()
	return stepMenu(t, m, tea.WindowSizeMsg{Width: 60, Height: 24}, initCmd())
}

func TestMenuListsBoards(t *testing.T) {
	st := menuStore(t)
	if _, err := st.CreateBoard("um", 3); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateBoard("dois", 2); err != nil {
		t.Fatal(err)
	}
	m := openedMenu(t, st)
	if len(m.boards) != 2 {
		t.Fatalf("queria 2 quadros, obtive %#v", m.boards)
	}
	view := m.View()
	for _, want := range []string{"um", "dois", "▸"} {
		if !strings.Contains(view, want) {
			t.Errorf("View do menu deveria conter %q:\n%s", want, view)
		}
	}
	m = stepMenu(t, m, k("down"), k("down")) // clamp no último
	if m.cursor != 1 {
		t.Errorf("cursor: queria 1, obtive %d", m.cursor)
	}
	m = stepMenu(t, m, k("up"))
	if m.cursor != 0 {
		t.Errorf("cursor: queria 0, obtive %d", m.cursor)
	}
}

func TestMenuOpensExistingBoard(t *testing.T) {
	st := menuStore(t)
	b, err := st.CreateBoard("alvo", 4)
	if err != nil {
		t.Fatal(err)
	}
	b.Columns[0].Cards = []store.Card{{Title: "card"}}
	if err := st.SaveBoard(b); err != nil {
		t.Fatal(err)
	}
	m := openedMenu(t, st)
	m = stepMenu(t, m, k("enter"))
	if m.Selected == nil {
		t.Fatal("enter deveria selecionar o quadro")
	}
	if m.Selected.ID != b.ID || m.Selected.Name != "alvo" ||
		len(m.Selected.Columns) != 4 || m.Selected.Columns[0].Cards[0].Title != "card" {
		t.Errorf("quadro errado: %+v", m.Selected)
	}
}

func TestMenuCreateFlow(t *testing.T) {
	st := menuStore(t)
	m := openedMenu(t, st)
	m = stepMenu(t, m, k("n"))
	if m.mode != menuName {
		t.Fatalf("n deveria abrir entrada de nome, modo=%d", m.mode)
	}
	m = stepMenu(t, m, k("o"), k("u"), k("t"), k("r"), k("o"), k("enter"))
	if m.mode != menuColumns {
		t.Fatalf("enter no nome deveria pedir colunas, modo=%d", m.mode)
	}
	m = stepMenu(t, m, k("3"))
	if m.Selected == nil || m.Selected.Name != "outro" || len(m.Selected.Columns) != 3 {
		t.Fatalf("criação falhou: %+v", m.Selected)
	}
	list, _ := st.ListBoards()
	if len(list) != 1 {
		t.Errorf("banco deveria ter 1 quadro, tem %#v", list)
	}
}

func TestMenuColumnsDigitOutOfRangeIsNoOp(t *testing.T) {
	st := menuStore(t)
	m := openedMenu(t, st)
	m = stepMenu(t, m, k("n"), k("x"), k("enter"))
	m = stepMenu(t, m, k("7"), k("0"))
	if m.Selected != nil {
		t.Error("7/0 não deveriam criar nada")
	}
	if m.mode != menuColumns {
		t.Errorf("deveria continuar pedindo colunas, modo=%d", m.mode)
	}
	list, _ := st.ListBoards()
	if len(list) != 0 {
		t.Errorf("nenhum quadro deveria existir: %#v", list)
	}
}

func TestMenuEnterDefaultsToThreeColumns(t *testing.T) {
	st := menuStore(t)
	m := openedMenu(t, st)
	m = stepMenu(t, m, k("n"), k("a"), k("enter"), k("enter"))
	if m.Selected == nil {
		t.Fatal("enter deveria criar com 3 colunas")
	}
	if len(m.Selected.Columns) != 3 {
		t.Errorf("queria 3 colunas, obtive %d", len(m.Selected.Columns))
	}
}

func TestMenuDuplicateNameGoesBackWithError(t *testing.T) {
	st := menuStore(t)
	if _, err := st.CreateBoard("dup", 3); err != nil {
		t.Fatal(err)
	}
	m := openedMenu(t, st)
	m = stepMenu(t, m, k("n"), k("d"), k("u"), k("p"), k("enter"), k("3"))
	if m.Selected != nil {
		t.Error("nome duplicado não deve selecionar nada")
	}
	if m.mode != menuName {
		t.Errorf("erro de criação deveria voltar ao nome, modo=%d", m.mode)
	}
	if !strings.Contains(m.err, "já existe") {
		t.Errorf("erro esperado 'já existe', obtive %q", m.err)
	}
	if m.ti.Value() != "dup" {
		t.Errorf("nome deveria continuar editável, obtive %q", m.ti.Value())
	}
	list, _ := st.ListBoards()
	if len(list) != 1 {
		t.Errorf("contagem de quadros mudou: %#v", list)
	}
}

func TestMenuQuitWithoutSelection(t *testing.T) {
	st := menuStore(t)
	if _, err := st.CreateBoard("qualquer", 3); err != nil {
		t.Fatal(err)
	}
	m := openedMenu(t, st)
	m = stepMenu(t, m, k("q"))
	if m.Selected != nil {
		t.Error("q deveria sair sem selecionar quadro")
	}
}

func TestMenuEscFromNameReturnsToList(t *testing.T) {
	st := menuStore(t)
	m := openedMenu(t, st)
	m = stepMenu(t, m, k("n"), k("a"), k("esc"))
	if m.mode != menuList {
		t.Errorf("esc deveria voltar à lista, modo=%d", m.mode)
	}
}

func TestMenuEmptyNameRejected(t *testing.T) {
	st := menuStore(t)
	m := openedMenu(t, st)
	m = stepMenu(t, m, k("n"), k(" "), k("enter"))
	if m.mode != menuName {
		t.Errorf("nome vazio deveria manter a entrada de nome, modo=%d", m.mode)
	}
	if m.err != "nome vazio" {
		t.Errorf("erro esperado, obtive %q", m.err)
	}
}
