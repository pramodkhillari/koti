package logger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Logger writes JSONL session events to a file concurrently.
type Logger struct {
	mu   sync.Mutex
	file *os.File
}

type entry struct {
	TS      string `json:"ts"`
	Session string `json:"session"`
	Host    string `json:"host"`
	Stream  string `json:"stream,omitempty"`
	Type    string `json:"type"`
	Data    string `json:"data"`
}

// New creates a Logger that appends to path, creating parent dirs as needed.
func New(path string) (*Logger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) // #nosec G304
	if err != nil {
		return nil, fmt.Errorf("open log: %w", err)
	}
	return &Logger{file: f}, nil
}

// Write appends one JSONL event.
func (l *Logger) Write(session, host, stream, typ, data string) {
	e := entry{
		TS:      time.Now().UTC().Format(time.RFC3339Nano),
		Session: session,
		Host:    host,
		Stream:  stream,
		Type:    typ,
		Data:    data,
	}
	b, _ := json.Marshal(e)
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.file, "%s\n", b)
}

// Close flushes and closes the underlying file.
func (l *Logger) Close() {
	if l.file != nil {
		l.file.Close()
	}
}
