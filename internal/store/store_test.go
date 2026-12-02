package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefault(t *testing.T) {
	b := Default()
	if len(b.Columns) != 3 {
		t.Fatalf("queria 3 colunas, obtive %d", len(b.Columns))
	}
	want := []string{"A Fazer", "Fazendo", "Feito"}
	for i, w := range want {
		if b.Columns[i].Title != w {
			t.Errorf("coluna %d: queria %q, obtive %q", i, w, b.Columns[i].Title)
		}
		if b.Columns[i].Cards == nil {
			t.Errorf("coluna %d: Cards deve ser fatia vazia não-nil", i)
		}
	}
}

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, _ := openTempP(t)
	return s
}

func openTempP(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kanban.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func TestCreateAndLoadBoard(t *testing.T) {
	s := openTemp(t)
	b, err := s.CreateBoard("teste", 4)
	if err != nil {
		t.Fatal(err)
	}
	if b.ID == 0 || b.Name != "teste" {
		t.Fatalf("board mal povoado: %+v", b)
	}
	want := []string{"A Fazer", "Fazendo", "Feito", "Coluna 4"}
	if len(b.Columns) != 4 {
		t.Fatalf("queria 4 colunas, obtive %d", len(b.Columns))
	}
	for i, w := range want {
		if b.Columns[i].Title != w {
			t.Errorf("coluna %d: queria %q, obtive %q", i, w, b.Columns[i].Title)
		}
		if b.Columns[i].Cards == nil {
			t.Errorf("coluna %d: Cards deveria ser não-nil", i)
		}
	}
}

func TestBoardRoundTripKeepsOrderAndDescription(t *testing.T) {
	s, path := openTempP(t)
	b, err := s.CreateBoard("rt", 3)
	if err != nil {
		t.Fatal(err)
	}
	b.Columns[0].Cards = []Card{
		{Title: "um"},
		{Title: "dois", Description: "detalhes do dois"},
		{Title: "café ☕"},
	}
	b.Columns[2].Cards = []Card{{Title: "feito?", Description: "concluída"}}
	if err := s.SaveBoard(b); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadBoard(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Columns[0].Cards) != 3 ||
		got.Columns[0].Cards[1].Title != "dois" || got.Columns[0].Cards[1].Description != "detalhes do dois" ||
		got.Columns[0].Cards[2].Title != "café ☕" || got.Columns[0].Cards[0].Description != "" {
		t.Errorf("round-trip divergiu: %#v", got.Columns[0].Cards)
	}
	if len(got.Columns[2].Cards) != 1 || got.Columns[2].Cards[0].Description != "concluída" {
		t.Errorf("description não persistiu na 3ª coluna: %#v", got.Columns[2].Cards)
	}
	if got.Name != "rt" {
		t.Errorf("nome: queria rt, obtive %q", got.Name)
	}
	// Re-Open: dados sobrevivem ao fechamento do banco.
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	again, err := s2.LoadBoard(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Columns[0].Cards) != 3 || again.Columns[0].Cards[1].Description != "detalhes do dois" {
		t.Errorf("re-Open divergiu: %#v", again.Columns[0].Cards)
	}
}

func TestOpenMigratesDescriptionColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "antigo.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	old := `
CREATE TABLE boards (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL DEFAULT (datetime('now')));
CREATE TABLE columns (id INTEGER PRIMARY KEY,
  board_id INTEGER NOT NULL REFERENCES boards(id) ON DELETE CASCADE,
  position INTEGER NOT NULL, title TEXT NOT NULL,
  UNIQUE(board_id, position), UNIQUE(board_id, title));
CREATE TABLE cards (id INTEGER PRIMARY KEY,
  column_id INTEGER NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  position INTEGER NOT NULL, title TEXT NOT NULL,
  done INTEGER NOT NULL DEFAULT 0,
  UNIQUE(column_id, position));
INSERT INTO boards (name) VALUES ('velho');
INSERT INTO columns (board_id, position, title) VALUES (1, 0, 'A Fazer');
INSERT INTO cards (column_id, position, title, done) VALUES (1, 0, 'antiga', 1);
`
	if _, err := db.Exec(old); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b, err := s.LoadBoard(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Columns[0].Cards) != 1 || b.Columns[0].Cards[0].Title != "antiga" || b.Columns[0].Cards[0].Description != "" {
		t.Fatalf("card antigo deveria migrar com descrição vazia: %#v", b.Columns[0].Cards)
	}
	b.Columns[0].Cards[0].Description = "agora tem descrição"
	if err := s.SaveBoard(b); err != nil {
		t.Fatal(err)
	}
	again, err := s.LoadBoard(1)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Columns[0].Cards[0].Description; got != "agora tem descrição" {
		t.Errorf("descrição não gravou no banco migrado: %q", got)
	}
}

func TestSaveBoardReplaces(t *testing.T) {
	s := openTemp(t)
	b, _ := s.CreateBoard("sub", 3)
	b.Columns[0].Cards = []Card{{Title: "a"}, {Title: "b"}, {Title: "c"}}
	if err := s.SaveBoard(b); err != nil {
		t.Fatal(err)
	}
	b.Columns[0].Cards = []Card{{Title: "z"}}
	if err := s.SaveBoard(b); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadBoard(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Columns[0].Cards) != 1 || got.Columns[0].Cards[0].Title != "z" {
		t.Errorf("save deveria substituir os cards: %#v", got.Columns[0].Cards)
	}
}

func TestListBoards(t *testing.T) {
	s := openTemp(t)
	first, err := s.CreateBoard("alpha", 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateBoard("beta", 2); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListBoards()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "alpha" || list[1].Name != "beta" {
		t.Fatalf("listagem errada: %#v", list)
	}
	if list[0].ID != first.ID {
		t.Errorf("id do primeiro: queria %d, obtive %d", first.ID, list[0].ID)
	}
}

func TestCreateBoardValidation(t *testing.T) {
	s := openTemp(t)
	if _, err := s.CreateBoard("  ", 3); err == nil {
		t.Error("nome vazio deveria dar erro")
	}
	if _, err := s.CreateBoard("ok", 0); err == nil {
		t.Error("0 colunas deveria dar erro")
	}
	if _, err := s.CreateBoard("ok", MaxColumns+1); err == nil {
		t.Errorf("%d colunas deveria dar erro", MaxColumns+1)
	}
	if _, err := s.CreateBoard("ok", 1); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreateBoard("ok", 3)
	if err == nil || !strings.Contains(err.Error(), "já existe") {
		t.Errorf("nome duplicado: queria erro claro, obtive %v", err)
	}
	n, err := s.ListBoards()
	if err != nil || len(n) != 1 {
		t.Errorf("tentativas inválidas não devem criar quadros: %#v err=%v", n, err)
	}
}

func TestSaveBoardValidation(t *testing.T) {
	s := openTemp(t)
	b, _ := s.CreateBoard("val", 2)
	b.Columns[0].Title = ""
	if err := s.SaveBoard(b); err == nil {
		t.Error("título vazio deveria dar erro")
	}
	b.Columns[0].Title = b.Columns[1].Title // duplicado
	if err := s.SaveBoard(b); err == nil {
		t.Error("título repetido deveria dar erro")
	}
}

func TestDefaultTitles(t *testing.T) {
	if got := DefaultTitles(4); len(got) != 4 || got[3] != "Coluna 4" {
		t.Errorf("DefaultTitles(4) = %#v", got)
	}
	if got := DefaultTitles(6); len(got) != 6 || got[5] != "Coluna 6" {
		t.Errorf("DefaultTitles(6) = %#v", got)
	}
}

// ---- importação do legado ----

func writeLegacy(path, content string) {
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		panic(err)
	}
}

func TestOpenImportsLegacyJSON(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "board.json")
	writeLegacy(jsonPath, `{"columns":[
		{"title":"Backlog","cards":["planejar"]},
		{"title":"A Fazer","cards":["escrever","café"]},
		{"title":"Feito","cards":[]}]}`)
	s, err := Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.LegacyImported {
		t.Fatalf("deveria importar o legado; err=%v", s.LegacyImportErr)
	}
	list, _ := s.ListBoards()
	if len(list) != 1 || list[0].Name != "board" {
		t.Fatalf("queria quadro 'board', obtive %#v", list)
	}
	b, err := s.LoadBoard(list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Columns) != 3 ||
		len(b.Columns[0].Cards) != 1 || b.Columns[0].Cards[0].Title != "planejar" ||
		len(b.Columns[1].Cards) != 2 || b.Columns[1].Cards[1].Title != "café" || b.Columns[1].Cards[1].Description != "" ||
		len(b.Columns[2].Cards) != 0 {
		t.Errorf("cards importados errados: %#v", b.Columns)
	}
	if _, err := os.Stat(jsonPath); !errors.Is(err, os.ErrNotExist) {
		t.Error("board.json deveria ter sido renomeado")
	}
	if _, err := os.Stat(jsonPath + ".migrated"); err != nil {
		t.Errorf("falta board.json.migrated: %v", err)
	}
}

func TestOpenLegacyRejectsTooManyColumns(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "board.json")
	var cols []string
	for i := range MaxColumns + 1 {
		cols = append(cols, `{"title":"c`+string(rune('a'+i))+`","cards":[]}`)
	}
	writeLegacy(jsonPath, `{"columns":[`+strings.Join(cols, ",")+`]}`)
	s, err := Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.LegacyImportErr == nil {
		t.Fatal("7 colunas acima do limite deveria dar erro não-fatal")
	}
	if list, _ := s.ListBoards(); len(list) != 0 {
		t.Errorf("importação rejeitada não pode deixar quadro: %#v", list)
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Error("JSON rejeitado deveria continuar intacto no lugar")
	}
	if _, err := s.CreateBoard("novo", 3); err != nil {
		t.Errorf("banco continua usável: %v", err)
	}
}

func TestOpenLegacyCorrupted(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "board.json")
	writeLegacy(jsonPath, "isso não é json {{{")
	s, err := Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.LegacyImported || s.LegacyImportErr == nil {
		t.Errorf("corrompido: queria LegacyImportErr, obtive imported=%v err=%v", s.LegacyImported, s.LegacyImportErr)
	}
	if _, err := s.CreateBoard("novo", 3); err != nil {
		t.Errorf("importação ruim não pode impedir o uso do banco: %v", err)
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Error("o JSON intacto deveria continuar no lugar")
	}
}

func TestOpenSkipsImportWhenBoardsExist(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "kanban.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateBoard("primeiro", 3); err != nil {
		t.Fatal(err)
	}
	s.Close()

	writeLegacy(filepath.Join(filepath.Dir(dbPath), "board.json"),
		`{"columns":[{"title":"Fantasma","cards":[]}]}`)
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if s2.LegacyImported {
		t.Error("banco com quadros não deve importar legado")
	}
	list, _ := s2.ListBoards()
	if len(list) != 1 || list[0].Name != "primeiro" {
		t.Errorf("queria só 'primeiro', obtive %#v", list)
	}
}

func TestOpenLegacyRejectsOversized(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "board.json")
	if err := os.WriteFile(jsonPath, make([]byte, maxLegacySize+256), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.LegacyImported || s.LegacyImportErr == nil {
		t.Errorf("arquivo acima do limite deve ser rejeitado: imported=%v err=%v", s.LegacyImported, s.LegacyImportErr)
	}
	list, _ := s.ListBoards()
	if len(list) != 0 {
		t.Errorf("nada deveria ser inserido: %#v", list)
	}
}

func TestOpenLegacyCommitSurvivesRenameFailure(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "board.json")
	if err := os.WriteFile(jsonPath, []byte(`{"columns":[{"title":"A","cards":[]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "sub", "kanban.db")
	// sub/ existe após o Open; o rename do JSON falha quando o diretório
	// que o contém fica sem escrita (mesmo uid, sem root).
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })

	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM boards`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("pré-condição: banco vazio, tem %d quadros", n)
	}
	s.importLegacy(jsonPath)
	if !s.LegacyImported {
		t.Fatalf("commit deveria contar como importado mesmo com rename falho; err=%v", s.LegacyImportErr)
	}
	if s.LegacyImportErr == nil {
		t.Error("rename falho deveria aparecer em LegacyImportErr")
	}
	list, _ := s.ListBoards()
	if len(list) != 1 || list[0].Name != "board" {
		t.Errorf("quadro deveria existir: %#v", list)
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Error("JSON sem rename deveria continuar no lugar (cópia conhecida)")
	}
}

func TestOpenLegacyRejectsBlankOrDuplicateTitle(t *testing.T) {
	for name, content := range map[string]string{
		"em branco": `{"columns":[{"title":"   ","cards":[]}]}`,
		"duplicado": `{"columns":[{"title":"A","cards":[]},{"title":" A ","cards":[]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			jsonPath := filepath.Join(dir, "board.json")
			writeLegacy(jsonPath, content)
			s, err := Open(filepath.Join(dir, "kanban.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if s.LegacyImported || s.LegacyImportErr == nil {
				t.Fatalf("deveria rejeitar título %s: imported=%v err=%v", name, s.LegacyImported, s.LegacyImportErr)
			}
			if list, _ := s.ListBoards(); len(list) != 0 {
				t.Errorf("nada deveria ser inserido: %#v", list)
			}
			if _, err := os.Stat(jsonPath); err != nil {
				t.Error("JSON rejeitado deveria continuar no lugar")
			}
		})
	}
}

// TestRoundTripColumnsAndCards — porta do teste pedido pela dev-task de smoke
// (round-trip de colunas e cards preservando ordem e títulos). O caminho era
// JSON; agora round-trip é SQLite.
func TestRoundTripColumnsAndCards(t *testing.T) {
	s := openTemp(t)
	b, err := s.CreateBoard("smoke", 1)
	if err != nil {
		t.Fatal(err)
	}
	b.Columns = []Column{
		{Title: "Backlog", Cards: []Card{{Title: "ideia"}, {Title: "outra ideia"}}},
		{Title: "A Fazer", Cards: []Card{}},
		{Title: "Fazendo", Cards: []Card{{Title: "tarefa em andamento"}}},
		{Title: "Feito", Cards: []Card{{Title: "concluída", Description: "entregue"}}},
	}
	if err := s.SaveBoard(b); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadBoard(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Columns) != len(b.Columns) {
		t.Fatalf("queria %d colunas, obtive %d", len(b.Columns), len(got.Columns))
	}
	for i, want := range b.Columns {
		if got.Columns[i].Title != want.Title {
			t.Errorf("coluna %d: queria título %q, obtive %q", i, want.Title, got.Columns[i].Title)
		}
		if !reflect.DeepEqual(got.Columns[i].Cards, want.Cards) {
			t.Errorf("coluna %d: queria cards %#v, obtive %#v", i, want.Cards, got.Columns[i].Cards)
		}
	}
}
