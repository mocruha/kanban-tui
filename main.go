package main

import (
	"encoding/json"
	"errors"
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
		version, err := s.st.SaveBoardVersion(req.Board)
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		if s.onDone != nil {
			s.onDone(ui.SaveResultMsg{Err: err, Version: version})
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
	reload := func() (*store.Board, error) { return st.LoadBoard(b.ID) }
	p = tea.NewProgram(ui.New(b).WithReload(reload), tea.WithAltScreen(), tea.WithMouseCellMotion())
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

// openStore abre o banco e avisa sobre a importação do board.json legado.
func openStore(dbPath string) (*store.Store, error) {
	st, err := store.Open(dbPath)
	if err != nil {
		return nil, err
	}
	if st.LegacyImported {
		fmt.Fprintln(os.Stderr, "board.json legado importado como o quadro \"board\"")
	}
	if st.LegacyImportErr != nil {
		fmt.Fprintln(os.Stderr, "aviso:", st.LegacyImportErr)
	}
	return st, nil
}

// run implementa a CLI: `kanban [nome] [--columns n] [--db path]` e os
// subcomandos headless que os agentes usam (ls/ensure/add/move).
func run(dbPath string, args []string, columns int, columnsSet bool) error {
	if len(args) > 0 {
		switch args[0] {
		case "ls":
			return cmdLS(dbPath, args[1:])
		case "ensure":
			return cmdEnsure(dbPath, args[1:])
		case "add":
			return cmdAdd(dbPath, args[1:])
		case "move":
			return cmdMove(dbPath, args[1:])
		}
	}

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

	st, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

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

// parseFlags devolve stop=true quando -h já imprimiu a ajuda (o comando não
// deve continuar), e erro para flag inválida.
func parseFlags(fs *flag.FlagSet, args []string) (stop bool, err error) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

func cmdLS(dbPath string, args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "saída em JSON")
	if stop, err := parseFlags(fs, args); err != nil {
		return err
	} else if stop {
		return nil
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("uso: kanban ls [--json] [board]")
	}
	st, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if fs.NArg() == 0 {
		list, err := st.ListBoards()
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(list)
		}
		for _, b := range list {
			fmt.Printf("%d\t%s\tv%d\n", b.ID, b.Name, b.Version)
		}
		return nil
	}

	b, err := st.LoadBoardByName(fs.Arg(0))
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(b)
	}
	fmt.Printf("%s (v%d)\n", b.Name, b.Version)
	for _, c := range b.Columns {
		fmt.Printf("  %s (%d)\n", c.Title, len(c.Cards))
		for _, card := range c.Cards {
			fmt.Printf("    - %s\n", card.Title)
		}
	}
	return nil
}

func cmdEnsure(dbPath string, args []string) error {
	fs := flag.NewFlagSet("ensure", flag.ContinueOnError)
	cols := fs.Int("columns", 3, fmt.Sprintf("número de colunas ao criar (1-%d)", store.MaxColumns))
	titlesFlag := fs.String("titles", "", "títulos das colunas separados por vírgula")
	if stop, err := parseFlags(fs, args); err != nil {
		return err
	} else if stop {
		return nil
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("uso: kanban ensure [--columns n | --titles \"A,B,C\"] <board>")
	}
	var titles []string
	if *titlesFlag != "" {
		for _, t := range strings.Split(*titlesFlag, ",") {
			if t = strings.TrimSpace(t); t == "" {
				return fmt.Errorf("--titles tem título vazio")
			}
			titles = append(titles, t)
		}
	} else {
		if *cols < 1 || *cols > store.MaxColumns {
			return fmt.Errorf("--columns precisa estar entre 1 e %d", store.MaxColumns)
		}
		titles = store.DefaultTitles(*cols)
	}
	st, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	b, created, err := st.EnsureBoard(fs.Arg(0), titles)
	if err != nil {
		return err
	}
	if created {
		fmt.Printf("criado: %s (v%d)\n", b.Name, b.Version)
	} else {
		fmt.Printf("existente: %s (v%d)\n", b.Name, b.Version)
	}
	return nil
}

func cmdAdd(dbPath string, args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	desc := fs.String("desc", "", "descrição do card")
	if stop, err := parseFlags(fs, args); err != nil {
		return err
	} else if stop {
		return nil
	}
	if fs.NArg() != 3 {
		return fmt.Errorf("uso: kanban add [--desc texto] <board> <coluna> <título>")
	}
	st, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := st.AddCard(fs.Arg(0), fs.Arg(1), fs.Arg(2), *desc); err != nil {
		return err
	}
	fmt.Printf("ok: %q em %s/%s\n", fs.Arg(2), fs.Arg(0), fs.Arg(1))
	return nil
}

func cmdMove(dbPath string, args []string) error {
	fs := flag.NewFlagSet("move", flag.ContinueOnError)
	if stop, err := parseFlags(fs, args); err != nil {
		return err
	} else if stop {
		return nil
	}
	if fs.NArg() != 3 {
		return fmt.Errorf("uso: kanban move <board> <título> <coluna>")
	}
	st, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	moved, err := st.MoveCard(fs.Arg(0), fs.Arg(1), fs.Arg(2))
	if err != nil {
		return err
	}
	if !moved {
		fmt.Printf("já está: %q em %s/%s\n", fs.Arg(1), fs.Arg(0), fs.Arg(2))
		return nil
	}
	fmt.Printf("movido: %q -> %s/%s\n", fs.Arg(1), fs.Arg(0), fs.Arg(2))
	return nil
}

func usage() {
	fmt.Fprint(os.Stderr, `uso:
  kanban [--db path] [--columns n] [board]          abre o quadro (cria se não existir)
  kanban ls [--json] [board]                        lista quadros ou mostra um
  kanban ensure [--columns n | --titles "A,B,C"] board  cria o quadro só se não existir
  kanban add [--desc texto] board coluna título     adiciona um card ao fim da coluna
  kanban move board título coluna                   move o card para o fim da coluna

Nomes de quadro "ls", "ensure", "add" e "move" são reservados pelos subcomandos.

flags:
`)
	flag.PrintDefaults()
}

func main() {
	flag.Usage = usage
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
