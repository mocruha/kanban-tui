// Package store guarda os quadros Kanban em SQLite (sqlite.go, menu.go e
// CRUD) e conhece só o formato JSON legado para a importação única.
package store

import "fmt"

// MaxColumns é o limite de colunas por quadro.
const MaxColumns = 6

// Card é uma tarefa: título obrigatório e descrição opcional. Não existe flag
// de concluída: o card está concluído quando ocupa a última coluna do quadro.
type Card struct {
	Title       string
	Description string
}

// Column é uma coluna do quadro. Cards é fatia não-nil sempre.
type Column struct {
	Title string
	Cards []Card
}

// Board é o quadro inteiro. Suporta N colunas (1..MaxColumns), na ordem em
// que estão gravadas; ID, Name e Version vêm do banco. Version cresce a cada
// gravação (TUI ou CLI) e é o que permite a uma instância aberta recarregar
// quando outra escreveu.
type Board struct {
	ID      int64
	Name    string
	Version int64
	Columns []Column
}

// DefaultTitles retorna os títulos padrão das primeiras n colunas: as três
// fixas A Fazer / Fazendo / Feito e, além delas, "Coluna 4".."Coluna 6".
func DefaultTitles(n int) []string {
	titles := []string{"A Fazer", "Fazendo", "Feito"}
	for i := len(titles); i < MaxColumns; i++ {
		titles = append(titles, fmt.Sprintf("Coluna %d", i+1))
	}
	return titles[:n]
}

// Default retorna um quadro vazio com as três colunas fixas (sem ID: nunca
// foi gravado). Serve a testes e chamadas que só precisam do esqueleto.
func Default() *Board {
	return &Board{Columns: emptyBoard(DefaultTitles(3))}
}
