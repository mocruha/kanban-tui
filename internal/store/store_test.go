package store

import (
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

func TestLoadMissingFile(t *testing.T) {
	b, err := Load("/caminho/que/nao/existe/board.json")
	if err != nil {
		t.Fatalf("arquivo inexistente deve dar board default, não erro: %v", err)
	}
	if len(b.Columns) != 3 {
		t.Fatalf("default tinha que ter 3 colunas")
	}
}

func TestLoadValid(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/board.json"
	content := `{"columns":[
		{"title":"A Fazer","cards":["escrever planilha"]},
		{"title":"Fazendo","cards":[]},
		{"title":"Feito","cards":["café","boleca"]}]}`
	if err := writeFile(p, content); err != nil {
		t.Fatal(err)
	}
	b, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Columns[2].Cards) != 2 || b.Columns[2].Cards[0].Title != "café" {
		t.Errorf("coluna Feito incorreta: %#v", b.Columns[2].Cards)
	}
	if b.Columns[1].Cards == nil {
		t.Errorf("cards omitidos/null devem virar fatia vazia não-nil")
	}
}

func TestLoadInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/board.json"
	if err := writeFile(p, "isso não é json {{{"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("JSON corrompido deve retornar erro, não board")
	}
}

func TestLoadRejectsZeroColumns(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/board.json"
	if err := writeFile(p, `{"columns":[]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("0 colunas deve dar erro")
	}
}

func TestLoadAcceptsVariableColumns(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/board.json"
	content := `{"columns":[
		{"title":"Backlog","cards":[]},
		{"title":"A Fazer","cards":["x"]},
		{"title":"Fazendo","cards":[]},
		{"title":"Feito","cards":[]}]}`
	if err := writeFile(p, content); err != nil {
		t.Fatal(err)
	}
	b, err := Load(p)
	if err != nil {
		t.Fatalf("4 colunas deveriam carregar: %v", err)
	}
	if len(b.Columns) != 4 || b.Columns[0].Title != "Backlog" || b.Columns[1].Cards[0].Title != "x" {
		t.Errorf("colunas customizadas deveriam ser preservadas: %#v", b.Columns)
	}
}

func TestSaveRoundTrip(t *testing.T) {
	p := t.TempDir() + "/sub/board.json"
	b := Default()
	b.Columns[0].Cards = append(b.Columns[0].Cards, Card{Title: "café ☕"}, Card{Title: "ir ao médico"})
	if err := Save(p, b); err != nil {
		t.Fatalf("Save: %v", err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("Save deveria criar diretório e arquivo: %v", err)
	}
	if !strings.Contains(string(data), "\"cards\"") {
		t.Errorf("JSON deveria ser indentado legível, obtive:\n%s", data)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Errorf("arquivo temporário deveria ter sumido, dir tem %d entradas", len(entries))
	}
	b2, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	b.ModTime = b2.ModTime // mtime é estado de leitura, não conteúdo
	if !reflect.DeepEqual(b, b2) {
		t.Errorf("round-trip divergiu:\n%#v\n%#v", b, b2)
	}
}

func TestLoadKeepsTitlesAndModTime(t *testing.T) {
	p := t.TempDir() + "/board.json"
	b := Default()
	b.Columns[0].Title = "Backlog" // colunas renomeadas à mão são preservadas
	if err := Save(p, b); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Columns[0].Title != "Backlog" {
		t.Errorf("título customizado deveria ser preservado, obtive %q", got.Columns[0].Title)
	}
	if got.ModTime.IsZero() {
		t.Error("ModTime deveria ser preenchido pelo Load")
	}
}

func TestLoadRejectsEmptyTitle(t *testing.T) {
	p := t.TempDir() + "/board.json"
	if err := writeFile(p, `{"columns":[{"title":"","cards":[]},{"title":"B","cards":[]},{"title":"C","cards":[]}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("coluna sem título deve dar erro")
	}
}

func TestLoadRejectsDuplicateTitles(t *testing.T) {
	p := t.TempDir() + "/board.json"
	if err := writeFile(p, `{"columns":[{"title":"X","cards":[]},{"title":"X","cards":[]},{"title":"C","cards":[]}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("títulos repetidos devem dar erro")
	}
}

func TestLoadRejectsOversizedFile(t *testing.T) {
	p := t.TempDir() + "/board.json"
	big := make([]byte, MaxFileSize+1)
	if err := os.WriteFile(p, big, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("arquivo acima do limite deve dar erro claro, não travar")
	}
}

func TestSaveIfUnchangedNoConflict(t *testing.T) {
	p := t.TempDir() + "/board.json"
	b := Default()
	b.Columns[0].Cards = []Card{{Title: "a"}}
	if err := Save(p, b); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	loaded.Columns[0].Cards = append(loaded.Columns[0].Cards, Card{Title: "b"})
	conflicted, err := SaveIfUnchanged(p, loaded)
	if err != nil || conflicted {
		t.Fatalf("sem conflito: conflicted=%v err=%v", conflicted, err)
	}
	if _, err := os.Stat(p + ".bak"); !os.IsNotExist(err) {
		t.Error("não deveria criar .bak sem conflito")
	}
}

func TestSaveIfUnchangedBacksUpConflict(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/board.json"
	b := Default()
	if err := Save(p, b); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	// Outra instância (ou um editor) grava por cima depois da leitura.
	other := Default()
	other.Columns[1].Cards = []Card{{Title: "da outra instância"}}
	if err := Save(p, other); err != nil {
		t.Fatal(err)
	}
	conflicted, err := SaveIfUnchanged(p, loaded)
	if err != nil {
		t.Fatal(err)
	}
	if !conflicted {
		t.Fatal("mtime mudou desde o Load: deveria detectar conflito")
	}
	bak, err := os.ReadFile(p + ".bak")
	if err != nil || !strings.Contains(string(bak), "da outra instância") {
		t.Errorf(".bak deveria guardar a versão do disco: err=%v\n%s", err, bak)
	}
	now, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(now.Columns[1].Cards) != 0 {
		t.Error("o arquivo principal deveria conter a versão salva pela nossa instância")
	}
}

// ---- SQLite ----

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

func TestBoardRoundTripKeepsOrderAndDone(t *testing.T) {
	s, path := openTempP(t)
	b, err := s.CreateBoard("rt", 3)
	if err != nil {
		t.Fatal(err)
	}
	b.Columns[0].Cards = []Card{{Title: "um"}, {Title: "dois", Done: true}, {Title: "café ☕"}}
	b.Columns[2].Cards = []Card{{Title: "feito?", Done: true}}
	if err := s.SaveBoard(b); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadBoard(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Columns[0].Cards) != 3 ||
		got.Columns[0].Cards[1].Title != "dois" || !got.Columns[0].Cards[1].Done ||
		got.Columns[0].Cards[2].Title != "café ☕" || got.Columns[0].Cards[0].Done {
		t.Errorf("round-trip divergiu: %#v", got.Columns[0].Cards)
	}
	if len(got.Columns[2].Cards) != 1 || !got.Columns[2].Cards[0].Done {
		t.Errorf("done não persistiu na 3ª coluna: %#v", got.Columns[2].Cards)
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
	if len(again.Columns[0].Cards) != 3 || !again.Columns[0].Cards[1].Done {
		t.Errorf("re-Open divergiu: %#v", again.Columns[0].Cards)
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

func TestOpenImportsLegacyJSON(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "board.json")
	content := `{"columns":[
		{"title":"Backlog","cards":["planejar"]},
		{"title":"A Fazer","cards":["escrever","café"]},
		{"title":"Feito","cards":[]}]}`
	if err := writeFile(jsonPath, content); err != nil {
		t.Fatal(err)
	}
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
	if b.Columns[0].Cards[0].Title != "planejar" || b.Columns[1].Cards[1].Title != "café" || b.Columns[1].Cards[1].Done {
		t.Errorf("cards importados errados: %#v %#v", b.Columns[0].Cards, b.Columns[1].Cards)
	}
	if _, err := os.Stat(jsonPath); !errors.Is(err, os.ErrNotExist) {
		t.Error("board.json deveria ter sido renomeado")
	}
	if _, err := os.Stat(jsonPath + ".migrated"); err != nil {
		t.Errorf("falta board.json.migrated: %v", err)
	}
}

func TestOpenLegacyCorrupted(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "board.json")
	if err := writeFile(jsonPath, "isso não é json {{{"); err != nil {
		t.Fatal(err)
	}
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

	if err := writeFile(filepath.Join(filepath.Dir(dbPath), "board.json"),
		`{"columns":[{"title":"Fantasma","cards":[]}]}`); err != nil {
		t.Fatal(err)
	}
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
