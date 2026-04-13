package cmd

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/khillaripramod/koti/internal/config"
	"github.com/khillaripramod/koti/internal/tui"
	"github.com/spf13/cobra"
)

var connectCmd = &cobra.Command{
	Use:   "connect",
	Short: "Start a multi-host interactive TUI session",
	Args:  cobra.ArbitraryArgs,
	RunE:  runConnect,
}

var connectFlags struct {
	hostsFile string
	hosts     []string
	groups    []string
	identity  string
	port      int
	layout    string
	broadcast string
	logFile   string
	logFormat string
	readOnly  bool
	user      string
}

func init() {
	f := connectCmd.Flags()
	f.StringVarP(&connectFlags.hostsFile, "hosts-file", "f", "", "Path to hosts YAML file")
	f.StringArrayVarP(&connectFlags.hosts, "host", "H", nil, "Host to connect (user@host), repeatable or comma-separated")
	f.StringArrayVarP(&connectFlags.groups, "group", "g", nil, "Group name, repeatable")
	f.StringVarP(&connectFlags.identity, "identity", "i", "", "SSH identity file")
	f.StringVarP(&connectFlags.user, "user", "u", "", "SSH username override for all target hosts")
	f.IntVarP(&connectFlags.port, "port", "p", 0, "SSH port override")
	f.StringVar(&connectFlags.layout, "layout", "auto", "Grid layout: auto|2x2|3x3|rows|cols")
	f.StringVar(&connectFlags.broadcast, "broadcast", "off", "Broadcast mode: off|all|group|filter")
	f.StringVar(&connectFlags.logFile, "log-file", "", "Path to log file")
	f.StringVar(&connectFlags.logFormat, "log-format", "jsonl", "Log format: jsonl")
	f.BoolVar(&connectFlags.readOnly, "read-only", false, "Disable command send, view only")
}

func runConnect(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	rawHosts := append([]string{}, connectFlags.hosts...)
	rawHosts = append(rawHosts, args...)
	rawHosts = splitHosts(rawHosts)

	hosts, err := config.ResolveHosts(cfg, connectFlags.hostsFile, rawHosts, connectFlags.groups)
	if err != nil {
		return fmt.Errorf("hosts: %w", err)
	}
	if len(hosts) == 0 {
		return fmt.Errorf("no hosts specified; use -f, -H, or -g")
	}

	if connectFlags.user != "" {
		for i := range hosts {
			hosts[i].User = connectFlags.user
		}
	}

	m := tui.New(hosts, tui.Options{
		Layout:    connectFlags.layout,
		Broadcast: connectFlags.broadcast,
		LogFile:   connectFlags.logFile,
		LogFormat: connectFlags.logFormat,
		ReadOnly:  connectFlags.readOnly,
		Identity:  connectFlags.identity,
		Port:      connectFlags.port,
	})

	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err = p.Run()
	return err
}

func splitHosts(items []string) []string {
	var out []string
	for _, item := range items {
		for _, part := range strings.Split(item, ",") {
			h := strings.TrimSpace(part)
			if h == "" {
				continue
			}
			out = append(out, h)
		}
	}
	return out
}
