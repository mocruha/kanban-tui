package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"kanban/internal/store"
)

type menuMode int

const (
	menuList menuMode = iota
	menuName
	menuColumns
)

// MenuModel é a tela inicial: lista os quadros do banco e permite abrir um
// ou criar outro (nome + nº de colunas). I/O só dentro de tea.Cmd.
type MenuModel struct {
	st     *store.Store
	boards []store.BoardInfo
	cursor int

	mode menuMode
	ti   textinput.Model
	name string // nome confirmado na etapa anterior (criação)
	err  string

	width  int
	height int

	// Selected é o quadro escolhido (ou criado) quando o programa encerra;
	// nil significa "sair sem escolher".
	Selected *store.Board
}

// BoardsListedMsg carrega o resultado de store.ListBoards.
type BoardsListedMsg struct {
	Boards []store.BoardInfo
	Err    error
}

// BoardSelectedMsg carrega o resultado de store.LoadBoard.
type BoardSelectedMsg struct {
	Board *store.Board
	Err   error
}

// BoardCreatedMsg carrega o resultado de store.CreateBoard.
type BoardCreatedMsg struct {
	Board *store.Board
	Err   error
}

func NewMenu(st *store.Store) MenuModel {
	ti := textinput.New()
	ti.CharLimit = 60
	return MenuModel{st: st, mode: menuList, ti: ti, width: 80, height: 24}
}

func (m MenuModel) Init() tea.Cmd {
	st := m.st
	return func() tea.Msg {
		bs, err := st.ListBoards()
		return BoardsListedMsg{Boards: bs, Err: err}
	}
}

func (m MenuModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case BoardsListedMsg:
		if msg.Err != nil {
			m.err = msg.Err.Error()
			return m, nil
		}
		m.boards = msg.Boards
		m.cursor = min(max(m.cursor, 0), max(len(m.boards)-1, 0))
		return m, nil

	case BoardSelectedMsg:
		if msg.Err != nil {
			m.err = msg.Err.Error()
			return m, nil
		}
		m.Selected = msg.Board
		return m, tea.Quit

	case BoardCreatedMsg:
		if msg.Err != nil {
			// Nome duplicado ou inválido: volta a editar o nome com o erro.
			m.err = msg.Err.Error()
			m.mode = menuName
			m.ti.SetValue(m.name)
			m.ti.Focus()
			return m, nil
		}
		m.Selected = msg.Board
		return m, tea.Quit

	case tea.KeyMsg:
		return m.updateKey(msg)
	}
	return m, nil
}

func (m MenuModel) updateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.mode {
	case menuList:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "up":
			m.cursor = max(m.cursor-1, 0)
		case "down":
			m.cursor = min(m.cursor+1, max(len(m.boards)-1, 0))
		case "enter":
			if len(m.boards) == 0 {
				return m, nil
			}
			m.err = ""
			id := m.boards[m.cursor].ID
			st := m.st
			return m, func() tea.Msg {
				board, err := st.LoadBoard(id)
				return BoardSelectedMsg{Board: board, Err: err}
			}
		case "n":
			m.mode = menuName
			m.err = ""
			m.name = ""
			m.ti.SetValue("")
			m.ti.Focus()
		}

	case menuName:
		switch msg.String() {
		case "esc":
			m.mode = menuList
			m.ti.Blur()
			m.err = ""
		case "enter":
			name := strings.TrimSpace(m.ti.Value())
			if name == "" {
				m.err = "nome vazio"
				return m, nil
			}
			m.name = name
			m.mode = menuColumns
			m.ti.Blur()
			m.err = ""
		default:
			var cmd tea.Cmd
			m.ti, cmd = m.ti.Update(msg)
			return m, cmd
		}

	case menuColumns:
		switch s := msg.String(); {
		case s == "esc":
			m.mode = menuList
			m.err = ""
		case s == "enter":
			return m.create(3)
		case len(s) == 1 && s[0] >= '1' && s[0] <= '0'+byte(store.MaxColumns):
			return m.create(int(s[0] - '0'))
		}
	}
	return m, nil
}

func (m MenuModel) create(columns int) (tea.Model, tea.Cmd) {
	st, name := m.st, m.name
	return m, func() tea.Msg {
		board, err := st.CreateBoard(name, columns)
		return BoardCreatedMsg{Board: board, Err: err}
	}
}

// ---- visual ----

var (
	menuPanel   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	menuTitle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("205"))
	menuItemSel = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
)

func (m MenuModel) View() string {
	w := min(max(m.width, 30), 60)

	var body []string
	body = append(body, menuTitle.Render("kanban · quadros"), "")
	switch m.mode {
	case menuList:
		if len(m.boards) == 0 {
			body = append(body, dim.Render("nenhum quadro — n cria o primeiro"))
		}
		for i, b := range m.boards {
			if i == m.cursor {
				body = append(body, menuItemSel.Render("▸ "+b.Name))
			} else {
				body = append(body, dim.Render("  "+b.Name))
			}
		}
		body = append(body, "", dim.Render(truncate("↑↓ selecionar · enter abrir · n novo · q sair", w-4)))
	case menuName:
		m.ti.Width = max(w-10, 10)
		body = append(body, "Nome do quadro:", "  "+m.ti.View(), "",
			dim.Render(truncate("enter confirma · esc cancela", w-4)))
	case menuColumns:
		body = append(body,
			fmt.Sprintf("Quadro %q", m.name),
			"Quantas colunas? 1–6 · Enter = 3 · Esc cancela",
			"", dim.Render(truncate("1–6 cria · enter = 3 · esc cancela", w-4)))
	}
	if m.err != "" {
		body = append(body, "", warn.Render(truncate(m.err, w-4)))
	}

	lines := make([]string, len(body))
	for i, l := range body {
		lines[i] = truncate(l, w-4)
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
		menuPanel.Width(w).Render(strings.Join(lines, "\n")))
}
