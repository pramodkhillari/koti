package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
)

var logsCmd = &cobra.Command{
	Use:   "logs",
	Short: "Query stored session logs",
	RunE:  runLogs,
}

var logsFlags struct {
	file    string
	session string
	host    string
	group   string
	since   string
	until   string
	level   string
	tail    int
	follow  bool
	output  string
}

func init() {
	f := logsCmd.Flags()
	f.StringVar(&logsFlags.file, "file", "", "Log file path")
	f.StringVar(&logsFlags.session, "session", "", "Filter by session ID")
	f.StringVar(&logsFlags.host, "host", "", "Filter by host name")
	f.StringVar(&logsFlags.group, "group", "", "Filter by group name")
	f.StringVar(&logsFlags.since, "since", "", "Show events since duration or timestamp (e.g. 1h, 2026-04-12T10:00:00Z)")
	f.StringVar(&logsFlags.until, "until", "", "Show events until duration or timestamp")
	f.StringVar(&logsFlags.level, "level", "all", "Filter level: info|warn|error|all")
	f.IntVar(&logsFlags.tail, "tail", 0, "Show last N lines")
	f.BoolVar(&logsFlags.follow, "follow", false, "Follow log output")
	f.StringVar(&logsFlags.output, "output", "table", "Output format: table|json")
}

func runLogs(cmd *cobra.Command, args []string) error {
	logFile := logsFlags.file
	if logFile == "" {
		home, _ := os.UserHomeDir()
		logFile = home + "/.local/share/koti/logs/session.jsonl"
	}

	f, err := os.Open(logFile) // #nosec G304 — user-supplied path is intentional
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	defer f.Close()

	var sinceTime, untilTime time.Time
	if logsFlags.since != "" {
		sinceTime, err = parseTimeOrDuration(logsFlags.since)
		if err != nil {
			return fmt.Errorf("--since: %w", err)
		}
	}
	if logsFlags.until != "" {
		untilTime, err = parseTimeOrDuration(logsFlags.until)
		if err != nil {
			return fmt.Errorf("--until: %w", err)
		}
	}

	var lines []map[string]any
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var entry map[string]any
		if jsonErr := json.Unmarshal(scanner.Bytes(), &entry); jsonErr != nil {
			continue
		}
		if logsFlags.session != "" && entry["session"] != logsFlags.session {
			continue
		}
		if logsFlags.host != "" && entry["host"] != logsFlags.host {
			continue
		}
		if logsFlags.group != "" && entry["group"] != logsFlags.group {
			continue
		}
		if !sinceTime.IsZero() {
			ts, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(entry["ts"]))
			if ts.Before(sinceTime) {
				continue
			}
		}
		if !untilTime.IsZero() {
			ts, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(entry["ts"]))
			if ts.After(untilTime) {
				continue
			}
		}
		lines = append(lines, entry)
	}

	if logsFlags.tail > 0 && len(lines) > logsFlags.tail {
		lines = lines[len(lines)-logsFlags.tail:]
	}

	for _, entry := range lines {
		if logsFlags.output == "json" {
			b, _ := json.Marshal(entry)
			fmt.Println(string(b))
		} else {
			fmt.Printf("[%s] %-15s %-10s %s\n",
				entry["ts"], entry["host"], entry["type"], entry["data"])
		}
	}
	return nil
}

func parseTimeOrDuration(s string) (time.Time, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return time.Now().Add(-d), nil
	}
	formats := []string{time.RFC3339, time.RFC3339Nano}
	for _, layout := range formats {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse %q as duration or timestamp", s)
}
