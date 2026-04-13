package tui

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/khillaripramod/koti/internal/config"
	"github.com/khillaripramod/koti/internal/logger"
	sshpool "github.com/khillaripramod/koti/internal/ssh"
)

// BroadcastMode controls which panes receive keystrokes.
type BroadcastMode int

const (
	BroadcastOff BroadcastMode = iota
	BroadcastAll
	BroadcastFilter
)

func (b BroadcastMode) String() string {
	switch b {
	case BroadcastAll:
		return "all"
	case BroadcastFilter:
		return "filter"
	default:
		return "off"
	}
}

// Options configures a connect session.
type Options struct {
	Layout    string
	Broadcast string
	LogFile   string
	LogFormat string
	ReadOnly  bool
	Identity  string
	Port      int
}

// Model is the root Bubble Tea model for koti connect.
type Model struct {
	hosts       []config.Host
	opts        Options
	tiles       []*Tile
	focused     int
	page        int // current page (0-based)
	broadcast   BroadcastMode
	pool        *sshpool.Pool
	log         *logger.Logger
	width       int
	height      int
	input       string
	filterStr   string
	showFilter  bool
	ready       bool
	errs        []string
	notice      string
	quitPending bool
	sessionID   string
	outputCh    chan outputMsg
}

// --- messages ---

type connectMsg struct {
	pool *sshpool.Pool
	errs []error
}

type shellsStartedMsg struct {
	stdinByPane map[int]io.WriteCloser
	errors      []string
}

type outputMsg struct {
	paneIdx int
	data    string
}

// New constructs the root model.
func New(hosts []config.Host, opts Options) *Model {
	tiles := make([]*Tile, len(hosts))
	for i, h := range hosts {
		tiles[i] = NewTile(h)
	}
	return &Model{
		hosts:     hosts,
		opts:      opts,
		tiles:     tiles,
		broadcast: parseBroadcast(opts.Broadcast),
		sessionID: fmt.Sprintf("sess_%s", time.Now().UTC().Format("20060102T150405Z")),
	}
}

func parseBroadcast(s string) BroadcastMode {
	switch s {
	case "all":
		return BroadcastAll
	case "filter":
		return BroadcastFilter
	default:
		return BroadcastOff
	}
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	m.outputCh = make(chan outputMsg, 512)

	// open log file if configured
	if m.opts.LogFile != "" {
		if l, err := logger.New(m.opts.LogFile); err == nil {
			m.log = l
		}
	} else {
		home, _ := os.UserHomeDir()
		logPath := filepath.Join(home, ".local", "share", "koti", "logs", m.sessionID+".jsonl")
		if l, err := logger.New(logPath); err == nil {
			m.log = l
		}
	}

	return tea.Batch(
		m.connectAll(),
		m.listenOutput(),
	)
}

func (m *Model) connectAll() tea.Cmd {
	hosts := m.hosts
	opts := m.opts
	return func() tea.Msg {
		cfg, _ := config.Load()
		identity := opts.Identity
		if identity == "" {
			identity = cfg.IdentityFile
		}
		pool, errs := sshpool.New(hosts, sshpool.ConnectOptions{
			Identity:              identity,
			Port:                  opts.Port,
			KnownHostsFile:        cfg.KnownHostsFile,
			StrictHostKeyChecking: cfg.StrictHostKeyChecking,
		})
		return connectMsg{pool: pool, errs: errs}
	}
}

func (m *Model) startShells() tea.Cmd {
	// capture slice info safely outside the goroutine
	type tileInfo struct {
		idx  int
		name string
	}
	infos := make([]tileInfo, len(m.tiles))
	for i, t := range m.tiles {
		infos[i] = tileInfo{i, t.Host.Name}
	}
	pool := m.pool
	outputCh := m.outputCh

	return func() tea.Msg {
		stdinMap := make(map[int]io.WriteCloser)
		var errs []string
		for _, c := range pool.Clients() {
			client := c
			for _, ti := range infos {
				if ti.name == client.Host.Name {
					idx := ti.idx
					stdin, err := client.StartShell(func(data string) {
						outputCh <- outputMsg{paneIdx: idx, data: data}
					})
					if err != nil {
						errs = append(errs, fmt.Sprintf("%s: %v", client.Host.Name, err))
					} else {
						stdinMap[idx] = stdin
					}
					break
				}
			}
		}
		return shellsStartedMsg{stdinByPane: stdinMap, errors: errs}
	}
}

func (m *Model) listenOutput() tea.Cmd {
	ch := m.outputCh
	return func() tea.Msg {
		return <-ch
	}
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		return m, nil

	case connectMsg:
		m.pool = msg.pool
		for _, e := range msg.errs {
			m.errs = append(m.errs, e.Error())
		}
		return m, m.startShells()

	case shellsStartedMsg:
		for idx, stdin := range msg.stdinByPane {
			m.tiles[idx].SetStdin(stdin)
		}
		for _, e := range msg.errors {
			m.errs = append(m.errs, e)
		}
		return m, nil

	case outputMsg:
		if msg.paneIdx < len(m.tiles) {
			m.tiles[msg.paneIdx].AppendOutput(msg.data)
			if m.log != nil {
				m.log.Write(m.sessionID, m.tiles[msg.paneIdx].Host.Name, "stdout", "output", msg.data)
			}
		}
		return m, m.listenOutput()

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)
	}

	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// filter input mode
	if m.showFilter {
		switch msg.Type {
		case tea.KeyEsc:
			m.showFilter = false
			m.filterStr = ""
		case tea.KeyEnter:
			m.showFilter = false
		case tea.KeyBackspace:
			if len(m.filterStr) > 0 {
				m.filterStr = m.filterStr[:len(m.filterStr)-1]
			}
		case tea.KeyRunes:
			m.filterStr += string(msg.Runes)
		}
		return m, nil
	}

	switch msg.Type {
	case tea.KeyCtrlC:
		return m.quit()
	case tea.KeyEsc:
		// exit single-host focus → back to broadcast all
		m.broadcast = BroadcastAll
		return m, nil
	case tea.KeyTab:
		m.focusNext(1)
		return m, nil
	case tea.KeyShiftTab:
		m.focusNext(-1)
		return m, nil
	case tea.KeyPgDown:
		m.setPage(m.page + 1)
		return m, nil
	case tea.KeyPgUp:
		m.setPage(m.page - 1)
		return m, nil
	case tea.KeyEnter:
		if !m.opts.ReadOnly && len(m.input) > 0 {
			m.sendInput()
		}
		return m, nil
	case tea.KeySpace:
		if !m.opts.ReadOnly {
			m.input += " "
		}
		return m, nil
	case tea.KeyBackspace:
		if len(m.input) > 0 {
			m.input = m.input[:len(m.input)-1]
		}
		return m, nil
	case tea.KeyCtrlF:
		m.showFilter = true
		m.filterStr = ""
		return m, nil
	case tea.KeyRunes:
		// double-qq to quit: first q arms, second q fires, any other key disarms
		if m.quitPending {
			m.quitPending = false
			if string(msg.Runes) == "q" {
				return m.quit()
			}
			m.notice = ""
			// fall through so the key is still processed normally
		}
		switch string(msg.Runes) {
		case "q":
			m.quitPending = true
			m.notice = "press q again to quit"
			return m, nil
		case "y":
			if err := copyToClipboard(m.latestError()); err != nil {
				m.notice = "copy failed: " + err.Error()
			} else {
				m.notice = "latest error copied"
			}
			return m, nil
		case "b":
			m.broadcast = (m.broadcast + 1) % 3
		case "/":
			if !m.opts.ReadOnly && m.input != "" {
				m.input += "/"
			} else {
				m.showFilter = true
				m.filterStr = ""
			}
		case "]":
			m.setPage(m.page + 1)
		case "[":
			m.setPage(m.page - 1)
		default:
			if !m.opts.ReadOnly {
				m.input += string(msg.Runes)
			}
		}
	}
	return m, nil
}

func (m *Model) latestError() string {
	if len(m.errs) == 0 {
		return ""
	}
	return m.errs[len(m.errs)-1]
}

func copyToClipboard(s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("no errors to copy")
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("clip")
	default:
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.Command("wl-copy")
		} else if _, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.Command("xclip", "-selection", "clipboard")
		} else if _, err := exec.LookPath("xsel"); err == nil {
			cmd = exec.Command("xsel", "--clipboard", "--input")
		} else {
			return fmt.Errorf("no clipboard tool found")
		}
	}

	cmd.Stdin = strings.NewReader(s)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("clipboard command failed: %w", err)
	}
	return nil
}

// focusNext moves focus forward (+1) or back (-1), wrapping pages.
func (m *Model) focusNext(delta int) {
	n := len(m.tiles)
	if n == 0 {
		return
	}
	m.focused = (m.focused + delta + n) % n
	// ensure the focused pane's page is visible
	pp := m.tilesPerPage()
	if pp > 0 {
		m.page = m.focused / pp
	}
}

// setPage clamps and sets the page.
func (m *Model) setPage(p int) {
	pp := m.tilesPerPage()
	if pp <= 0 {
		return
	}
	totalPages := (len(m.tiles) + pp - 1) / pp
	if p < 0 {
		p = 0
	}
	if p >= totalPages {
		p = totalPages - 1
	}
	m.page = p
}

// tilesPerPage returns how many panes fit on screen at once.
func (m *Model) tilesPerPage() int {
	cols, rows := gridDimensions(len(m.tiles), m.opts.Layout)
	return cols * rows
}

// handleMouse maps a mouse button press to a pane focus change.
func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	// determine which pane was clicked based on pixel position
	cols, rows := gridDimensions(len(m.tiles), m.opts.Layout)
	pp := cols * rows
	reservedRows := 3
	paneH := (m.height - reservedRows) / rows
	if paneH < 4 {
		paneH = 4
	}
	paneW := m.width / cols

	col := msg.X / paneW
	row := msg.Y / paneH
	if col >= cols || row >= rows {
		return m, nil
	}
	pageOffset := m.page * pp
	paneIdx := pageOffset + row*cols + col
	if paneIdx >= 0 && paneIdx < len(m.tiles) {
		m.focused = paneIdx
		m.broadcast = BroadcastOff // click = single host mode
	}
	return m, nil
}

func (m *Model) quit() (tea.Model, tea.Cmd) {
	if m.pool != nil {
		m.pool.Close()
	}
	if m.log != nil {
		m.log.Close()
	}
	return m, tea.Quit
}

func (m *Model) sendInput() {
	line := m.input
	m.input = ""
	for _, idx := range m.broadcastTargets() {
		m.tiles[idx].SendInput(line)
	}
	if m.log != nil {
		m.log.Write(m.sessionID, "*", "", "input",
			fmt.Sprintf("[broadcast:%s] %s", m.broadcast, line))
	}
}

func (m *Model) broadcastTargets() []int {
	switch m.broadcast {
	case BroadcastAll:
		all := make([]int, len(m.tiles))
		for i := range all {
			all[i] = i
		}
		return all
	case BroadcastFilter:
		if m.filterStr == "" {
			return []int{m.focused}
		}
		var out []int
		for i, t := range m.tiles {
			if strings.Contains(strings.ToLower(t.Host.Name), strings.ToLower(m.filterStr)) {
				out = append(out, i)
			}
		}
		if len(out) == 0 {
			return []int{m.focused}
		}
		return out
	default:
		return []int{m.focused}
	}
}

// --- styles ---

var (
	styleStatusBar = lipgloss.NewStyle().
			Background(lipgloss.Color("#5C7AEA")).
			Foreground(lipgloss.Color("#FFFFFF")).
			Padding(0, 1)

	styleError = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FF5F5F"))

	styleInputBar = lipgloss.NewStyle().
			Background(lipgloss.Color("#1E1E2E")).
			Foreground(lipgloss.Color("#CDD6F4")).
			Padding(0, 1)
)

// View implements tea.Model.
func (m *Model) View() string {
	if !m.ready {
		return "Connecting…"
	}

	cols, rows := gridDimensions(len(m.tiles), m.opts.Layout)
	pp := cols * rows
	reservedRows := 3 // status bar + input bar + padding
	paneH := (m.height - reservedRows) / rows
	if paneH < 4 {
		paneH = 4
	}
	paneW := m.width / cols

	// clamp page
	totalPages := (len(m.tiles) + pp - 1) / pp
	if totalPages < 1 {
		totalPages = 1
	}
	if m.page >= totalPages {
		m.page = totalPages - 1
	}

	pageOffset := m.page * pp
	activeTargets := make(map[int]bool, len(m.tiles))
	for _, idx := range m.broadcastTargets() {
		activeTargets[idx] = true
	}
	var gridRows []string
	for r := 0; r < rows; r++ {
		var row []string
		for c := 0; c < cols; c++ {
			globalIdx := pageOffset + r*cols + c
			if globalIdx < len(m.tiles) {
				isActive := activeTargets[globalIdx]
				// Keep inactive tiles in normal style; only active targets are highlighted.
				isDimmed := false
				row = append(row, m.tiles[globalIdx].Render(paneW, paneH, isActive, isDimmed))
			} else {
				// empty slot filler to keep grid square without breaking borders
				emptyLine := strings.Repeat(" ", paneW)
				emptyLines := make([]string, paneH)
				for i := range emptyLines {
					emptyLines[i] = emptyLine
				}
				row = append(row, strings.Join(emptyLines, "\n"))
			}
		}
		gridRows = append(gridRows, lipgloss.JoinHorizontal(lipgloss.Top, row...))
	}
	body := strings.Join(gridRows, "\n")

	focusedHost := ""
	if m.focused < len(m.tiles) {
		focusedHost = m.tiles[m.focused].Host.Name
	}
	pageInfo := ""
	if totalPages > 1 {
		pageInfo = fmt.Sprintf("  │  page %d/%d  [/] prev/next", m.page+1, totalPages)
	}
	broadcastHint := "b broadcast"
	if m.broadcast == BroadcastOff {
		broadcastHint = "Esc broadcast-all  b cycle"
	}
	notice := ""
	if m.notice != "" {
		notice = fmt.Sprintf("  │  %s", m.notice)
	}
	statusLine := styleStatusBar.Width(m.width).Render(
		fmt.Sprintf(" koti  │  broadcast:%s  │  focus: %s%s  │  qq quit  %s  ctrl+f filter  y copy-error%s",
			m.broadcast, focusedHost, pageInfo, broadcastHint, notice),
	)

	inputPrefix := "> "
	if m.showFilter {
		inputPrefix = "filter> "
	}
	cursor := m.input
	if m.showFilter {
		cursor = m.filterStr
	}
	inputLine := styleInputBar.Width(m.width).Render(inputPrefix + cursor + "▌")

	var parts []string
	parts = append(parts, body)
	for _, e := range m.errs {
		parts = append(parts, styleError.Render("ERR "+e))
	}
	parts = append(parts, statusLine, inputLine)
	return strings.Join(parts, "\n")
}

func gridDimensions(n int, layout string) (cols, rows int) {
	switch layout {
	case "rows":
		return 1, n
	case "cols":
		return n, 1
	case "2x2":
		return 2, 2
	case "3x3":
		return 3, 3
	default: // auto
		switch {
		case n <= 1:
			return 1, 1
		case n <= 2:
			return 2, 1
		case n <= 4:
			return 2, 2
		case n <= 6:
			return 3, 2
		default:
			return 3, (n + 2) / 3
		}
	}
}
