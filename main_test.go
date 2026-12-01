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
