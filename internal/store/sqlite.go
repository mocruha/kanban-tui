package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	sqlitepkg "modernc.org/sqlite" // driver "sqlite" puro Go, sem cgo
	sqlite3 "modernc.org/sqlite/lib"
)

// maxLegacySize limita o board.json aceito na importação.
const maxLegacySize = 10 << 20 // 10 MiB

const schema = `
CREATE TABLE IF NOT EXISTS boards (
  id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL DEFAULT (datetime('now')));
CREATE TABLE IF NOT EXISTS columns (
  id INTEGER PRIMARY KEY,
  board_id INTEGER NOT NULL REFERENCES boards(id) ON DELETE CASCADE,
  position INTEGER NOT NULL, title TEXT NOT NULL,
  UNIQUE(board_id, position), UNIQUE(board_id, title));
CREATE TABLE IF NOT EXISTS cards (
  id INTEGER PRIMARY KEY,
  column_id INTEGER NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  position INTEGER NOT NULL, title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  UNIQUE(column_id, position));
`

// BoardInfo é o resumo de um quadro para a lista do menu.
type BoardInfo struct {
	ID   int64
	Name string
}

// Store dá acesso a vários quadros em um arquivo SQLite.
type Store struct {
	db *sql.DB

	// LegacyImported informa que o board.json virou o quadro "board". Se o
	// rename para .migrated falhou, o motivo está em LegacyImportErr e o
	// original continua no lugar.
	LegacyImported bool
	// LegacyImportErr é o motivo de a importação não ter acontecido.
	// Não-fatal: o app segue com o banco como está.
	LegacyImportErr error
}

// Open abre (criando o schema) o banco em path.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("criar diretório de %s: %w", path, err)
	}
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("abrir %s: %w", path, err)
	}
	// O driver é uma máquina de estados por conexão; uma conexão evita
	// corrida de lock dentro do próprio processo.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("inicializar schema em %s: %w", path, err)
	}
	if err := s.migrateCards(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrar schema em %s: %w", path, err)
	}
	s.importLegacy(filepath.Join(filepath.Dir(path), "board.json"))
	return s, nil
}

// migrateCards adiciona a coluna description a bancos criados por versões
// anteriores (idempotente). Bancos novos já nascem com ela.
func (s *Store) migrateCards() error {
	has := func() (bool, error) {
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('cards') WHERE name = 'description'`).Scan(&n); err != nil {
			return false, fmt.Errorf("inspecionar cards: %w", err)
		}
		return n > 0, nil
	}
	ok, err := has()
	if err != nil || ok {
		return err
	}
	if _, err := s.db.Exec(`ALTER TABLE cards ADD COLUMN description TEXT NOT NULL DEFAULT ''`); err != nil {
		// Duas instâncias abrindo o banco antigo ao mesmo tempo: a outra já
		// pode ter adicionado a coluna. Recheca antes de falhar.
		if ok, checkErr := has(); checkErr == nil && ok {
			return nil
		}
		return fmt.Errorf("adicionar description: %w", err)
	}
	return nil
}

// Close libera o banco.
func (s *Store) Close() error { return s.db.Close() }

// importLegacy traz o board.json do diretório para o banco quando este ainda
// está vazio. Arquivos acima do limite são rejeitados antes do decode.
// Qualquer falha é registrada em LegacyImportErr e o app segue.
func (s *Store) importLegacy(jsonPath string) {
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM boards`).Scan(&n); err != nil {
		s.LegacyImportErr = fmt.Errorf("verificar quadros existentes: %w", err)
		return
	}
	if n > 0 {
		return // banco já tem quadros: nada a importar
	}
	if _, err := os.Stat(jsonPath); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.LegacyImportErr = fmt.Errorf("procurar legado em %s: %w", jsonPath, err)
		}
		return
	}
	committed, err := s.importLegacyFile(jsonPath)
	if committed {
		s.LegacyImported = true // dados no banco, mesmo se o rename falhou
	}
	if err != nil {
		s.LegacyImportErr = err
	}
}

// importLegacyFile insere o legado numa transação e renomeia o JSON. Se o
// COMMIT passou mas o rename falhou, os dados já estão no banco: devolve o
// erro (para o aviso) e marca LegacyImported internamente via flag própria.
func (s *Store) importLegacyFile(jsonPath string) (committed bool, err error) {
	f, err := os.Open(jsonPath)
	if err != nil {
		return false, fmt.Errorf("importar %s: %w", jsonPath, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLegacySize+1))
	if err != nil {
		return false, fmt.Errorf("importar %s: %w", jsonPath, err)
	}
	if len(data) > maxLegacySize {
		return false, fmt.Errorf("importar %s: arquivo grande demais (%d bytes, limite %d)", jsonPath, len(data), maxLegacySize)
	}
	cols, err := decodeLegacyColumns(data)
	if err != nil {
		return false, fmt.Errorf("importar %s: %w", jsonPath, err)
	}
	if len(cols) > MaxColumns {
		return false, fmt.Errorf("importar %s: %d colunas acima do limite de %d", jsonPath, len(cols), MaxColumns)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("importar %s: %w", jsonPath, err)
	}
	if err := insertBoard(tx, "board", cols); err != nil {
		tx.Rollback()
		return false, fmt.Errorf("importar %s: %w", jsonPath, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("importar %s: %w", jsonPath, err)
	}
	if err := os.Rename(jsonPath, jsonPath+".migrated"); err != nil {
		// Os dados já estão no banco; só o aviso de que ficou cópia velha.
		return true, fmt.Errorf("quadro legado importado, mas renomear %s falhou: %w", jsonPath, err)
	}
	return true, nil
}

func insertBoard(tx *sql.Tx, name string, cols []Column) error {
	res, err := tx.Exec(`INSERT INTO boards (name) VALUES (?)`, name)
	if err != nil {
		return err
	}
	boardID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	return insertColumns(tx, boardID, cols)
}

func insertColumns(tx *sql.Tx, boardID int64, cols []Column) error {
	for i, c := range cols {
		res, err := tx.Exec(`INSERT INTO columns (board_id, position, title) VALUES (?, ?, ?)`, boardID, i, c.Title)
		if err != nil {
			return err
		}
		colID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for j, card := range c.Cards {
			if _, err := tx.Exec(`INSERT INTO cards (column_id, position, title, description) VALUES (?, ?, ?, ?)`,
				colID, j, card.Title, card.Description); err != nil {
				return err
			}
		}
	}
	return nil
}

// isConstraint reconhece violação de UNIQUE/PRIMARY KEY/FK: o driver devolve
// *sqlite.Error com code SQLITE_CONSTRAINT, às vezes em subcódigo estendido.
func isConstraint(err error) bool {
	var se *sqlitepkg.Error
	if errors.As(err, &se) {
		return se.Code()&0xff == sqlite3.SQLITE_CONSTRAINT
	}
	return false
}

// ListBoards retorna os quadros por ordem de criação.
func (s *Store) ListBoards() ([]BoardInfo, error) {
	rows, err := s.db.Query(`SELECT id, name FROM boards ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("listar quadros: %w", err)
	}
	defer rows.Close()
	var out []BoardInfo
	for rows.Next() {
		var b BoardInfo
		if err := rows.Scan(&b.ID, &b.Name); err != nil {
			return nil, fmt.Errorf("listar quadros: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// CreateBoard cria um quadro com n colunas de títulos padrão
// (DefaultTitles). Nome vazio, duplicado ou n fora de 1..MaxColumns é erro.
func (s *Store) CreateBoard(name string, columns int) (*Board, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("nome do quadro vazio")
	}
	if columns < 1 || columns > MaxColumns {
		return nil, fmt.Errorf("número de colunas fora de 1..%d: %d", MaxColumns, columns)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	res, err := tx.Exec(`INSERT INTO boards (name) VALUES (?)`, name)
	if err != nil {
		tx.Rollback()
		if isConstraint(err) {
			return nil, fmt.Errorf("quadro %q já existe: %w", name, err)
		}
		return nil, fmt.Errorf("criar quadro %q: %w", name, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if err := insertColumns(tx, id, emptyBoard(DefaultTitles(columns))); err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("criar colunas de %q: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("criar quadro %q: %w", name, err)
	}
	return s.LoadBoard(id)
}

func emptyBoard(titles []string) []Column {
	cols := make([]Column, len(titles))
	for i, t := range titles {
		cols[i] = Column{Title: t, Cards: []Card{}}
	}
	return cols
}

// legacyColumn é o board.json antigo: cards como fatia de strings, sem
// estado de conclusão. A importação decodifica e converte para Card.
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
		title := strings.TrimSpace(lc.Title)
		if title == "" {
			return nil, fmt.Errorf("coluna %d sem título", i+1)
		}
		if seen[title] {
			return nil, fmt.Errorf("título de coluna repetido %q", title)
		}
		seen[title] = true
		cards := make([]Card, 0, len(lc.Cards))
		for _, s := range lc.Cards {
			cards = append(cards, Card{Title: s})
		}
		cols = append(cols, Column{Title: title, Cards: cards})
	}
	return cols, nil
}

// LoadBoard lê o quadro id com colunas e cards na ordem gravada.
func (s *Store) LoadBoard(id int64) (*Board, error) {
	b := &Board{ID: id}
	if err := s.db.QueryRow(`SELECT name FROM boards WHERE id = ?`, id).Scan(&b.Name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("quadro %d não existe", id)
		}
		return nil, fmt.Errorf("ler quadro %d: %w", id, err)
	}
	rows, err := s.db.Query(`
		SELECT c.id, c.title, k.title, COALESCE(k.description, '')
		FROM columns c
		LEFT JOIN cards k ON k.column_id = c.id
		WHERE c.board_id = ?
		ORDER BY c.position, k.position`, id)
	if err != nil {
		return nil, fmt.Errorf("ler colunas de %q: %w", b.Name, err)
	}
	defer rows.Close()
	colByID := map[int64]int{} // id da coluna -> índice em b.Columns
	for rows.Next() {
		var colID int64
		var colTitle string
		var cardTitle, cardDesc sql.NullString
		if err := rows.Scan(&colID, &colTitle, &cardTitle, &cardDesc); err != nil {
			return nil, fmt.Errorf("ler colunas de %q: %w", b.Name, err)
		}
		idx, ok := colByID[colID]
		if !ok {
			idx = len(b.Columns)
			colByID[colID] = idx
			b.Columns = append(b.Columns, Column{Title: colTitle, Cards: []Card{}})
		}
		if cardTitle.Valid {
			b.Columns[idx].Cards = append(b.Columns[idx].Cards, Card{
				Title:       cardTitle.String,
				Description: cardDesc.String,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ler colunas de %q: %w", b.Name, err)
	}
	return b, nil
}

// validateColumns aplica as regras de quadro: 1..MaxColumns colunas, títulos
// não vazios e únicos.
func validateColumns(cols []Column) error {
	if len(cols) == 0 {
		return errors.New("quadro sem colunas")
	}
	if len(cols) > MaxColumns {
		return fmt.Errorf("%d colunas acima do limite de %d", len(cols), MaxColumns)
	}
	seen := make(map[string]bool, len(cols))
	for i, c := range cols {
		if c.Title == "" {
			return fmt.Errorf("coluna %d sem título", i+1)
		}
		if seen[c.Title] {
			return fmt.Errorf("título de coluna repetido %q", c.Title)
		}
		seen[c.Title] = true
	}
	return nil
}

// SaveBoard reescreve colunas e cards do quadro (delete + insert na mesma
// transação; idempotente). O nome do quadro não muda por aqui.
func (s *Store) SaveBoard(b *Board) error {
	if b.ID == 0 {
		return errors.New("salvar quadro sem id")
	}
	if err := validateColumns(b.Columns); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM columns WHERE board_id = ?`, b.ID); err != nil {
		tx.Rollback()
		return fmt.Errorf("limpar colunas de %q: %w", b.Name, err)
	}
	if err := insertColumns(tx, b.ID, b.Columns); err != nil {
		tx.Rollback()
		return fmt.Errorf("gravar colunas de %q: %w", b.Name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("gravar quadro %q: %w", b.Name, err)
	}
	return nil
}
