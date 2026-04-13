package tui

import (
	"io"
	"regexp"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/khillaripramod/koti/internal/config"
)

// Tile represents a single host's terminal tile.
type Tile struct {
	Host      config.Host
	output    []string
	stdin     io.WriteCloser
	maxLines  int
	Connected bool
}

// Foreground-only colour helpers — no Background anywhere to prevent bleed.
var (
	colorActive       = lipgloss.Color("#5C7AEA")
	colorNormal       = lipgloss.Color("#585B70")
	colorDim          = lipgloss.Color("#3A3D4F")
	colorText         = lipgloss.AdaptiveColor{Dark: "#E6E9F2", Light: "#111827"}
	colorTextDim      = lipgloss.Color("#7C8096")
	colorOutDim       = lipgloss.Color("#6C7086")
	colorTitleActive  = lipgloss.AdaptiveColor{Dark: "#FFFFFF", Light: "#1F2937"}
	colorAccentNormal = lipgloss.AdaptiveColor{Dark: "#C8CFEE", Light: "#374151"}

	// OSC sequences: ESC ] ... BEL or ESC \
	ansiOSC = regexp.MustCompile(`\x1b\][^\a\x1b]*(?:\a|\x1b\\)`)
	// Single-character C1 escape functions: ESC X
	ansiC1 = regexp.MustCompile(`\x1b[@-Z\\-_]`)
)

func fg(c lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(c)
}

func fgBold(c lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(c).Bold(true)
}

// NewTile creates a new Tile for the given host.
func NewTile(host config.Host) *Tile {
	return &Tile{Host: host, maxLines: 500}
}

// SetStdin wires the tile's input to an SSH session stdin.
func (t *Tile) SetStdin(w io.WriteCloser) {
	t.stdin = w
	t.Connected = true
}

// AppendOutput adds raw text to the tile's output buffer.
func (t *Tile) AppendOutput(data string) {
	lines := strings.Split(data, "\n")
	t.output = append(t.output, lines...)
	if len(t.output) > t.maxLines {
		t.output = t.output[len(t.output)-t.maxLines:]
	}
}

// SendInput writes a line to the SSH session's stdin.
func (t *Tile) SendInput(line string) {
	if t.stdin == nil {
		t.AppendOutput("[not connected] > " + line)
		return
	}
	// #nosec G104 — write errors are non-fatal here
	_, _ = t.stdin.Write([]byte(line + "\n"))
}

// Render draws the tile using manually assembled Unicode box-drawing characters.
// We never call lipgloss Border() or Width/Height so lipgloss never pads any
// line and can never carry ANSI background state into the tile body.
func (t *Tile) Render(width, height int, active bool, dimmed bool) string {
	innerW := width - 2  // 1 box-drawing char each side
	innerH := height - 3 // top border + title line + bottom border
	if innerW < 2 {
		innerW = 2
	}
	if innerH < 1 {
		innerH = 1
	}

	// Pick border/accent colour.
	var bc lipgloss.Color
	switch {
	case active:
		bc = colorActive
	case dimmed:
		bc = colorDim
	default:
		bc = colorNormal
	}
	bfg := fg(bc)

	// Manual border characters — colour applied only to each individual char.
	tl := bfg.Render("╭")
	tr := bfg.Render("╮")
	bl := bfg.Render("╰")
	br := bfg.Render("╯")
	hline := bfg.Render(strings.Repeat("─", innerW))
	side := bfg.Render("│")

	// Title row: ▌ accent (1 col) + hostname — foreground only, no bg.
	connMark := "○"
	if t.Connected {
		connMark = "●"
	}
	var accentStyle, nameStyle lipgloss.Style
	switch {
	case active:
		accentStyle = fgBold(colorActive)
		nameStyle = fgBold(colorTitleActive)
	case dimmed:
		accentStyle = fg(colorDim)
		nameStyle = fg(colorTextDim)
	default:
		accentStyle = fg(colorAccentNormal)
		nameStyle = fgBold(colorText)
	}
	nameW := innerW - 1
	if nameW < 0 {
		nameW = 0
	}
	nameRunes := []rune(connMark + " " + t.Host.Name)
	if len(nameRunes) > nameW {
		nameRunes = nameRunes[:nameW]
	}
	namePadded := string(nameRunes) + strings.Repeat(" ", nameW-len(nameRunes))
	titleContent := accentStyle.Render("▌") + nameStyle.Render(namePadded)

	// Output rows — plain text coloured with foreground only.
	all := t.output
	if len(all) > innerH {
		all = all[len(all)-innerH:]
	}
	outStyleDim := fg(colorOutDim)
	contentRows := make([]string, innerH)
	for i := range contentRows {
		var line string
		if i < len(all) {
			line = strings.TrimRight(all[i], "\r")
			line = sanitizeOutputLine(line)
		}
		if lipgloss.Width(line) > innerW {
			line = lipgloss.NewStyle().MaxWidth(innerW).Render(line)
		}
		pad := strings.Repeat(" ", innerW-lipgloss.Width(line))
		if line != "" {
			if dimmed {
				// For dimmed tiles, remove remote ANSI colours and apply a subdued tint.
				plain := stripAllANSI(line)
				if lipgloss.Width(plain) > innerW {
					plain = lipgloss.NewStyle().MaxWidth(innerW).Render(plain)
				}
				pad = strings.Repeat(" ", innerW-lipgloss.Width(plain))
				contentRows[i] = outStyleDim.Render(plain) + pad
			} else {
				// Keep host output colours for active/non-dimmed tiles.
				contentRows[i] = line + pad
			}
		} else {
			contentRows[i] = strings.Repeat(" ", innerW)
		}
	}

	// Assemble final tile string — every line is exactly width visible cols.
	var sb strings.Builder
	sb.WriteString(tl + hline + tr + "\n")
	sb.WriteString(side + titleContent + side + "\n")
	for _, row := range contentRows {
		sb.WriteString(side + row + side + "\n")
	}
	sb.WriteString(bl + hline + br)
	return sb.String()
}

func sanitizeOutputLine(s string) string {
	// Remove OSC/C1 control escapes that can corrupt line layout, but preserve
	// CSI SGR colour escapes so command output colours still render.
	clean := ansiOSC.ReplaceAllString(s, "")
	clean = ansiC1.ReplaceAllString(clean, "")
	return clean
}

func stripAllANSI(s string) string {
	clean := sanitizeOutputLine(s)
	clean = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`).ReplaceAllString(clean, "")
	return clean
}
