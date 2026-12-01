package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	tea "github.com/charmbracelet/bubbletea"

	"kanban/internal/store"
	"kanban/internal/ui"
)

// defaultPath segue XDG: ~/.local/share/kanban/kanban.db (ou $XDG_DATA_HOME).
func defaultPath() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "kanban", "kanban.db")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".local", "share", "kanban", "kanban.db")
}

// saver grava pedidos de save EM ORDEM (fila + uma goroutine). Última
// gravação vence: sem detecção de conflito entre instâncias.
type saver struct {
	st       *store.Store
	requests chan ui.SaveMsg
	onDone   func(ui.SaveResultMsg)
	stopped  atomic.Bool

	mu      sync.Mutex
	lastErr error
}

func newSaver(st *store.Store, onDone func(ui.SaveResultMsg)) *saver {
	s := &saver{st: st, requests: make(chan ui.SaveMsg, 16), onDone: onDone}
	go s.loop()
	return s
}

func (s *saver) loop() {
	for req := range s.requests {
		err := s.st.SaveBoard(req.Board)
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		if s.onDone != nil {
			s.onDone(ui.SaveResultMsg{Err: err})
		}
	}
}

// save enfileira um pedido; depois de stop() os pedidos tardios são ignorados
// (o estado final é gravado pelo próprio runBoard).
func (s *saver) save(msg ui.SaveMsg) {
	if s.stopped.Load() {
		return
	}
	s.requests <- msg
}

// stop encerra a goroutine; esperar o canal drenado garante que result()
// reflete todas as gravações pedidas.
func (s *saver) stop() {
	if s.stopped.CompareAndSwap(false, true) {
		close(s.requests)
	}
}

func (s *saver) result() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// runBoard abre um quadro já carregado. O Program só existe depois de criado;
// o callback fecha sobre ele: Bubble Tea 1.3 não expõe ao main os Cmds do
// Update, então o modelo entrega cada SaveMsg por ui.SetSaveDst — o gravador
// roda fora do loop (em ordem) e devolve o desfecho via p.Send.
func runBoard(st *store.Store, b *store.Board) error {
	var p *tea.Program
	s := newSaver(st, func(r ui.SaveResultMsg) { p.Send(r) })
	p = tea.NewProgram(ui.New(b), tea.WithAltScreen(), tea.WithMouseCellMotion())
	ui.SetSaveDst(s.save)
	final, err := p.Run()
	s.stop() // espera as gravações pendentes antes de decidir o estado final
	if err != nil {
		return fmt.Errorf("erro na interface: %w", err)
	}

	m := final.(ui.Model)
	if s.result() != nil || m.SaveErr != nil || m.Changed {
		// Rede de segurança: grava o estado final (o quadro na tela é a
		// verdade). Cobre também o caso de a última gravação ter falhado.
		if err := st.SaveBoard(m.Board); err != nil {
			return fmt.Errorf("falhou SALVAR: %w\nseu quadro NÃO foi gravado", err)
		}
	}
	fmt.Println("salvo:", b.Name)
	return nil
}

// run implementa a CLI: `kanban [nome] [--columns n] [--db path]`.
// Sem nome, abre o menu; com nome, abre o quadro (criando-o se preciso).
func run(dbPath string, args []string, columns int, columnsSet bool) error {
	if len(args) > 1 {
		return fmt.Errorf("esperava no máximo um nome de quadro: kanban [nome] (kanban -h mostra o uso)")
	}
	name := ""
	if len(args) == 1 {
		if name = strings.TrimSpace(args[0]); name == "" {
			return fmt.Errorf("nome de quadro vazio")
		}
	}
	if name == "" && columnsSet {
		return fmt.Errorf("--columns exige um nome de quadro")
	}
	if columns < 1 || columns > store.MaxColumns {
		return fmt.Errorf("--columns precisa estar entre 1 e %d", store.MaxColumns)
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if st.LegacyImported {
		fmt.Fprintln(os.Stderr, "board.json legado importado como o quadro \"board\" (o arquivo virou board.json.migrated)")
	}
	if st.LegacyImportErr != nil {
		fmt.Fprintln(os.Stderr, "aviso:", st.LegacyImportErr)
	}

	var b *store.Board
	if name != "" {
		list, err := st.ListBoards()
		if err != nil {
			return err
		}
		for _, info := range list {
			if info.Name == name {
				b, err = st.LoadBoard(info.ID)
				if err != nil {
					return err
				}
				break
			}
		}
		if b == nil {
			if b, err = st.CreateBoard(name, columns); err != nil {
				return err
			}
		}
	} else {
		final, err := tea.NewProgram(ui.NewMenu(st), tea.WithAltScreen()).Run()
		if err != nil {
			return fmt.Errorf("erro na interface: %w", err)
		}
		if b = final.(ui.MenuModel).Selected; b == nil {
			return nil // saiu do menu sem escolher: não é erro
		}
	}
	return runBoard(st, b)
}

func main() {
	var columns int
	flag.IntVar(&columns, "columns", 3, fmt.Sprintf("número de colunas ao criar o quadro (1-%d)", store.MaxColumns))
	db := flag.String("db", defaultPath(), "arquivo SQLite dos quadros")
	flag.Parse()
	columnsSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "columns" {
			columnsSet = true
		}
	})

	if err := run(*db, flag.Args(), columns, columnsSet); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
