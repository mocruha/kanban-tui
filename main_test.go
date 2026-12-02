package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"kanban/internal/store"
	"kanban/internal/ui"
)

// TestSaverPersistsInOrder cobre o gravador do main: cada SaveMsg vira o
// banco e o desfecho volta pelo callback, em ordem.
func TestSaverPersistsInOrder(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	board, err := st.CreateBoard("ordem", 3)
	if err != nil {
		t.Fatal(err)
	}

	results := make(chan ui.SaveResultMsg, 4)
	s := newSaver(st, func(r ui.SaveResultMsg) { results <- r })

	for i, title := range []string{"um", "dois", "tres"} {
		board.Columns[0].Cards = append(board.Columns[0].Cards, store.Card{Title: title})
		s.save(ui.SaveMsg{Board: board})
		if r := <-results; r.Err != nil {
			t.Fatalf("gravação %d falhou: %v", i, r.Err)
		}
	}
	s.stop()

	got, err := st.LoadBoard(board.ID)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, c := range got.Columns[0].Cards {
		titles = append(titles, c.Title)
	}
	if strings.Join(titles, ",") != "um,dois,tres" {
		t.Errorf("banco deveria ter as 3 gravações na ordem, obtive %#v", got.Columns[0].Cards)
	}
	if err := s.result(); err != nil {
		t.Errorf("result: %v", err)
	}
}

// TestLiveReloadFromCLI prova o fluxo real: a TUI aberta (sem renderer no
// teste) recebe um card gravado por outra conexão e o polling recarrega.
func TestLiveReloadFromCLI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	b, _, err := st.EnsureBoard("2026-12-02", []string{"A Fazer", "Fazendo", "Revisão", "Feito"})
	if err != nil {
		t.Fatal(err)
	}
	p := tea.NewProgram(
		ui.New(b).WithReload(func() (*store.Board, error) { return st.LoadBoard(b.ID) }),
		tea.WithoutRenderer(),
		tea.WithInput(nil), // sem terminal no teste; o Quit vem de p.Send
	)
	go func() {
		time.Sleep(200 * time.Millisecond)
		if err := st.AddCard("2026-12-02", "Fazendo", "externo · card", ""); err != nil {
			t.Error(err)
		}
		time.Sleep(2 * time.Second)
		p.Send(tea.Quit())
	}()
	final, err := p.Run()
	if err != nil {
		t.Fatal(err)
	}
	got := final.(ui.Model)
	for _, c := range got.Board.Columns[1].Cards {
		if c.Title == "externo · card" {
			return
		}
	}
	t.Fatalf("a TUI não recarregou o card externo: %#v", got.Board.Columns[1].Cards)
}

// TestCLIHeadless cobre o caminho que os agentes usam: ensure idempotente,
// add com descrição e move por título.
func TestCLIHeadless(t *testing.T) {
	db := filepath.Join(t.TempDir(), "kanban.db")
	if err := cmdEnsure(db, []string{"--titles", "A Fazer,Fazendo,Revisão,Feito", "2026-12-02"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdEnsure(db, []string{"2026-12-02"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdAdd(db, []string{"--desc", "branch opencode/feat/x", "2026-12-02", "A Fazer", "opencode · proj: tarefa"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdMove(db, []string{"2026-12-02", "opencode · proj: tarefa", "Revisão"}); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	b, err := st.LoadBoardByName("2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Columns) != 4 || b.Columns[2].Title != "Revisão" {
		t.Fatalf("colunas inesperadas: %#v", b.Columns)
	}
	if len(b.Columns[2].Cards) != 1 {
		t.Fatalf("card deveria estar em Revisão: %#v", b.Columns)
	}
	card := b.Columns[2].Cards[0]
	if card.Title != "opencode · proj: tarefa" || card.Description != "branch opencode/feat/x" {
		t.Fatalf("card inesperado: %#v", card)
	}
}

// TestSaveSinkWired garante o contrato main↔ui: o main registra um destino e
// todo SaveMsg emitido pelo Update chega nele (e continua vindo pelo Cmd).
func TestSaveSinkWired(t *testing.T) {
	got := make(chan ui.SaveMsg, 1)
	ui.SetSaveDst(func(m ui.SaveMsg) { got <- m })
	defer ui.SetSaveDst(nil)

	st, err := store.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	b, err := st.CreateBoard("sink", 3)
	if err != nil {
		t.Fatal(err)
	}
	b.Columns[0].Cards = []store.Card{{Title: "a"}}

	var cur tea.Model = ui.New(b)
	var cmd tea.Cmd
	cur, cmd = cur.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")}) // move "a" p/ Fazendo
	if cmd == nil {
		t.Fatal("mover deveria pedir save")
	}
	select {
	case m := <-got:
		if m.Board != b || len(m.Board.Columns[1].Cards) != 1 {
			t.Errorf("SaveMsg inesperado: %#v", m)
		}
	case <-time.After(time.Second):
		t.Error("SaveDst não recebeu o SaveMsg")
	}
	if _, ok := cmd().(ui.SaveMsg); !ok {
		t.Error("o Cmd também deveria devolver SaveMsg")
	}
}
