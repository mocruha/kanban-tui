// Package store lê e grava os quadros Kanban em SQLite (sqlite.go). O
// JSON legado (este arquivo) ainda é lido/escrito até o cutover do main.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// MaxColumns é o limite de colunas por quadro.
const MaxColumns = 6

const (
	ColTodo  = "A Fazer"
	ColDoing = "Fazendo"
	ColDone  = "Feito"

	// MaxFileSize evita travar o app ao abrir um arquivo gigante por engano.
	MaxFileSize = 10 << 20 // 10 MiB
)

// Card é uma tarefa: título e flag de concluída (renderizada tachada).
type Card struct {
	Title string
	Done  bool
}

// Column é uma coluna do quadro. Cards é fatia não-nil sempre.
type Column struct {
	Title string
	Cards []Card
}

// Board é o quadro inteiro. Suporta N colunas (1..MaxColumns), na ordem em
// que estão gravadas. ID e Name identificam o quadro no banco; Default() e a
// leitura legada criam quadros sem ID.
type Board struct {
	ID      int64
	Name    string
	Columns []Column

	// ModTime é o mtime do arquivo JSON no momento da leitura (zero se não
	// existia). Só o caminho legado usa; sai no cutover para SQLite.
	ModTime time.Time
}

// DefaultTitles retorna os títulos padrão das primeiras n colunas: as três
// fixas A Fazer / Fazendo / Feito e, além delas, "Coluna 4".."Coluna 6".
func DefaultTitles(n int) []string {
	titles := []string{ColTodo, ColDoing, ColDone}
	for i := len(titles); i < MaxColumns; i++ {
		titles = append(titles, fmt.Sprintf("Coluna %d", i+1))
	}
	return titles[:n]
}

// Default retorna um quadro vazio com as três colunas fixas.
func Default() *Board {
	return &Board{Columns: []Column{
		{Title: ColTodo, Cards: []Card{}},
		{Title: ColDoing, Cards: []Card{}},
		{Title: ColDone, Cards: []Card{}},
	}}
}

// ---- formato legado (JSON) ----

// legacyColumn é o JSON antigo: cards como fatia de strings, sem estado de
// conclusão. A importação converte para Card preservando a ordem.
type legacyColumn struct {
	Title string   `json:"title"`
	Cards []string `json:"cards"`
}

func decodeLegacyColumns(data []byte) ([]Column, error) {
	var legacy struct {
		Columns []legacyColumn `json:"columns"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return nil, err
	}
	if len(legacy.Columns) == 0 {
		return nil, errors.New("esperava ao menos 1 coluna, achei 0")
	}
	cols := make([]Column, 0, len(legacy.Columns))
	seen := make(map[string]bool, len(legacy.Columns))
	for i, lc := range legacy.Columns {
		if lc.Title == "" {
			return nil, fmt.Errorf("coluna %d sem título", i+1)
		}
		if seen[lc.Title] {
			return nil, fmt.Errorf("título de coluna repetido %q", lc.Title)
		}
		seen[lc.Title] = true
		cards := make([]Card, 0, len(lc.Cards))
		for _, s := range lc.Cards {
			cards = append(cards, Card{Title: s})
		}
		cols = append(cols, Column{Title: lc.Title, Cards: cards})
	}
	return cols, nil
}

func encodeLegacyColumns(cols []Column) []legacyColumn {
	legacy := make([]legacyColumn, len(cols))
	for i, c := range cols {
		titles := make([]string, len(c.Cards))
		for j, card := range c.Cards {
			titles[j] = card.Title
		}
		legacy[i] = legacyColumn{Title: c.Title, Cards: titles}
	}
	return legacy
}

// Load lê o board legado de path. Arquivo inexistente não é erro: devolve
// Default(). JSON inválido ou schema inesperado é erro claro.
func Load(path string) (*Board, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("ler %s: %w", path, err)
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("ler %s: %w", path, err)
	}
	if st.Size() > MaxFileSize {
		return nil, fmt.Errorf("%s: arquivo grande demais (%d bytes, limite %d)", path, st.Size(), MaxFileSize)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("ler %s: %w", path, err)
	}

	cols, err := decodeLegacyColumns(data)
	if err != nil {
		return nil, fmt.Errorf("JSON inválido em %s: %w", path, err)
	}
	b := &Board{Columns: cols}
	b.ModTime = st.ModTime()
	return b, nil
}

// Save grava o board no formato legado de forma atômica (temp + fsync +
// rename). Cards concluídos não têm representação aqui: grava só os títulos.
func Save(path string, b *Board) error {
	data, err := json.MarshalIndent(struct {
		Columns []legacyColumn `json:"columns"`
	}{Columns: encodeLegacyColumns(b.Columns)}, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

// SaveIfUnchanged grava o legado; se o arquivo mudou desde a leitura (outra
// instância ou editor), guarda a versão do disco em <path>.bak antes de
// sobrescrever e reporta conflicted=true.
func SaveIfUnchanged(path string, b *Board) (conflicted bool, err error) {
	if st, err := os.Stat(path); err == nil {
		if !b.ModTime.IsZero() && !st.ModTime().Equal(b.ModTime) {
			if bak, err := os.ReadFile(path); err == nil {
				if err := os.WriteFile(path+".bak", bak, 0o644); err != nil {
					return false, fmt.Errorf("backup %s.bak: %w", path, err)
				}
			}
			conflicted = true
		}
	}
	return conflicted, Save(path, b)
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("criar diretório de %s: %w", path, err)
	}
	tmp, err := os.CreateTemp(dir, ".board-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op depois do Rename bem-sucedido
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
