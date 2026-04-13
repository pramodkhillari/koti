package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var replayCmd = &cobra.Command{
	Use:   "replay",
	Short: "Replay a prior session timeline",
	RunE:  runReplay,
}

var replayFlags struct {
	file    string
	session string
	host    string
	speed   string
	from    string
	to      string
}

func init() {
	f := replayCmd.Flags()
	f.StringVar(&replayFlags.file, "file", "", "Log file path")
	f.StringVar(&replayFlags.session, "session", "", "Session ID to replay")
	f.StringVar(&replayFlags.host, "host", "", "Filter by host")
	f.StringVar(&replayFlags.speed, "speed", "1x", "Replay speed: 0.5x|1x|2x|4x")
	f.StringVar(&replayFlags.from, "from", "", "Start from timestamp")
	f.StringVar(&replayFlags.to, "to", "", "Stop at timestamp")
}

func runReplay(cmd *cobra.Command, args []string) error {
	logFile := replayFlags.file
	if logFile == "" {
		home, _ := os.UserHomeDir()
		logFile = home + "/.local/share/koti/logs/session.jsonl"
	}

	speedMul, err := parseSpeed(replayFlags.speed)
	if err != nil {
		return err
	}

	f, err := os.Open(logFile) // #nosec G304 — user-supplied path is intentional
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	defer f.Close()

	var entries []map[string]any
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var entry map[string]any
		if jsonErr := json.Unmarshal(scanner.Bytes(), &entry); jsonErr != nil {
			continue
		}
		if replayFlags.session != "" && entry["session"] != replayFlags.session {
			continue
		}
		if replayFlags.host != "" && entry["host"] != replayFlags.host {
			continue
		}
		entries = append(entries, entry)
	}

	if len(entries) == 0 {
		fmt.Println("No matching entries found.")
		return nil
	}

	var lastTS time.Time
	for _, entry := range entries {
		ts, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(entry["ts"]))
		if !lastTS.IsZero() && speedMul > 0 {
			delay := time.Duration(float64(ts.Sub(lastTS)) / speedMul)
			if delay > 3*time.Second {
				delay = 3 * time.Second
			}
			time.Sleep(delay)
		}
		lastTS = ts
		fmt.Printf("[%s] %-15s %s\n", entry["ts"], entry["host"], entry["data"])
	}
	return nil
}

func parseSpeed(s string) (float64, error) {
	s = strings.TrimSuffix(s, "x")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("invalid speed %q, use 0.5x|1x|2x|4x", s)
	}
	return v, nil
}
