package audit

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Logger struct {
	path string
	f    *os.File
	mu   sync.Mutex
}

type Entry struct {
	Time     time.Time `json:"time"`
	Host     string    `json:"host"`
	Tool     string    `json:"tool"`
	Command  string    `json:"command,omitempty"`
	ExitCode int       `json:"exit_code"`
	BytesOut int       `json:"bytes_out"`
	BytesErr int       `json:"bytes_err"`
	Duration string    `json:"duration"`
	Error    string    `json:"error,omitempty"`
}

func New(path string) (*Logger, error) {
	if path == "" {
		return &Logger{}, nil // no-op logger
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("creating audit log dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, fmt.Errorf("opening audit log %q: %w", path, err)
	}
	return &Logger{path: path, f: f}, nil
}

func (l *Logger) Write(e Entry) {
	if l == nil || l.f == nil {
		return
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	data, err := json.Marshal(e)
	if err != nil {
		log.Printf("audit: marshal entry failed: %v", err)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// Write in one call so the line + newline can't be torn across writers.
	// Surface I/O errors to stderr — silent audit failures undermine the
	// entire security model this server leans on.
	if _, err := l.f.Write(append(data, '\n')); err != nil {
		log.Printf("audit: write to %q failed: %v", l.path, err)
	}
}

func (l *Logger) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	return l.f.Close()
}
