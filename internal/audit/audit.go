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

// DefaultMaxSize is the byte threshold that triggers a rotation. 10 MB keeps
// the active file readable in tools like less / jq without being so small
// that rotation churn dominates write costs.
const DefaultMaxSize = 10 * 1024 * 1024

// DefaultMaxFiles is the number of rotated files to keep on disk
// (audit.log.1 through audit.log.N). Older files are deleted on rotation.
const DefaultMaxFiles = 5

type Logger struct {
	path     string
	f        *os.File
	mu       sync.Mutex
	maxSize  int64
	maxFiles int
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

// New opens an audit log at path. maxSize and maxFiles control rotation:
// when the active file exceeds maxSize bytes, it's renamed to path.1 (with
// existing .1 → .2, etc., capped at maxFiles total rotated copies). Pass
// zero for either to use the package defaults (10 MB / 5 files).
//
// Pass an empty path to get a no-op logger (Write becomes a no-op).
func New(path string, maxSize int64, maxFiles int) (*Logger, error) {
	if path == "" {
		return &Logger{}, nil
	}
	if maxSize <= 0 {
		maxSize = DefaultMaxSize
	}
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFiles
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("creating audit log dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, fmt.Errorf("opening audit log %q: %w", path, err)
	}
	return &Logger{path: path, f: f, maxSize: maxSize, maxFiles: maxFiles}, nil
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
	// Check size after write. If we've crossed the threshold, rotate. This
	// is best-effort — a rotation failure shouldn't block future writes,
	// just degrade log retention.
	l.maybeRotate()
}

// maybeRotate checks the active file's size and rotates if it exceeds
// maxSize. Caller must hold l.mu.
func (l *Logger) maybeRotate() {
	if l.maxSize <= 0 || l.f == nil {
		return
	}
	info, err := l.f.Stat()
	if err != nil {
		log.Printf("audit: stat for rotation check failed: %v", err)
		return
	}
	if info.Size() < l.maxSize {
		return
	}
	if err := l.rotate(); err != nil {
		log.Printf("audit: rotation failed: %v", err)
	}
}

// rotate renames the active file to .1, shifts existing .1→.2, .2→.3, etc.,
// drops the oldest if it would exceed maxFiles, and opens a fresh active
// file. Caller must hold l.mu.
func (l *Logger) rotate() error {
	if err := l.f.Close(); err != nil {
		return fmt.Errorf("close active log: %w", err)
	}

	// Drop the oldest file if it would push us past maxFiles.
	oldest := fmt.Sprintf("%s.%d", l.path, l.maxFiles)
	_ = os.Remove(oldest) // ok if it didn't exist

	// Shift existing rotated files: .N-1 → .N, .N-2 → .N-1, ..., .1 → .2.
	for i := l.maxFiles - 1; i >= 1; i-- {
		from := fmt.Sprintf("%s.%d", l.path, i)
		to := fmt.Sprintf("%s.%d", l.path, i+1)
		if _, err := os.Stat(from); err == nil {
			if err := os.Rename(from, to); err != nil {
				return fmt.Errorf("shift %s → %s: %w", from, to, err)
			}
		}
	}

	// Move active to .1.
	if err := os.Rename(l.path, l.path+".1"); err != nil {
		return fmt.Errorf("rotate active to .1: %w", err)
	}

	// Open a fresh active file.
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return fmt.Errorf("open new active file: %w", err)
	}
	l.f = f
	return nil
}

func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	// Take the same mutex Write does so a Close happening concurrently with
	// a write in flight (or with rotate's reassignment of l.f) doesn't race.
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
