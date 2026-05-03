package audit

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoggerWritesEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")

	l, err := New(path, 1024*1024, 5)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer l.Close()

	l.Write(Entry{Host: "thor", Tool: "summary", ExitCode: 0})
	l.Write(Entry{Host: "mini", Tool: "docker_ps", ExitCode: 0})

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.Contains(string(data), `"host":"thor"`) {
		t.Errorf("log missing thor entry: %s", data)
	}
	if !strings.Contains(string(data), `"host":"mini"`) {
		t.Errorf("log missing mini entry: %s", data)
	}
	// Each entry should be one JSON line.
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	count := 0
	for scanner.Scan() {
		count++
	}
	if count != 2 {
		t.Errorf("expected 2 lines, got %d", count)
	}
}

// TestLoggerRotates verifies that crossing maxSize triggers a rotation:
// audit.log → audit.log.1 and a fresh audit.log opens.
func TestLoggerRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")

	// Tiny maxSize so we rotate after a couple of writes.
	const maxSize = int64(200)
	l, err := New(path, maxSize, 3)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer l.Close()

	// Write enough to push past 200 bytes — typical entry is ~120 bytes.
	for i := 0; i < 5; i++ {
		l.Write(Entry{Host: "thor", Tool: "summary", Command: "uptime"})
	}

	// audit.log.1 should now exist.
	if _, err := os.Stat(path + ".1"); os.IsNotExist(err) {
		t.Errorf("expected audit.log.1 to exist after rotation; got %v", err)
		// Diagnostic
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			t.Logf("  found in tmpdir: %s", e.Name())
		}
	}

	// Active audit.log should also exist (fresh file after rotation).
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Errorf("expected audit.log to exist after rotation")
	}
}

// TestLoggerCapsRotatedFiles verifies that older files are dropped when
// rotation count exceeds maxFiles.
func TestLoggerCapsRotatedFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")

	const maxFiles = 2
	l, err := New(path, int64(50), maxFiles)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer l.Close()

	// Force several rotations — each Write triggers a size check, and a
	// 50-byte cap means one entry per active file before rotation.
	for i := 0; i < 8; i++ {
		l.Write(Entry{Host: "thor", Tool: "summary", Command: fmt.Sprintf("call-%d", i)})
	}

	// audit.log.1 and audit.log.2 should exist; audit.log.3 should not.
	if _, err := os.Stat(path + ".1"); os.IsNotExist(err) {
		t.Errorf("audit.log.1 should exist")
	}
	if _, err := os.Stat(path + ".2"); os.IsNotExist(err) {
		t.Errorf("audit.log.2 should exist")
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Errorf("audit.log.3 should NOT exist (maxFiles=%d)", maxFiles)
	}
}

func TestNoopLogger(t *testing.T) {
	l, err := New("", 0, 0) // empty path = no-op
	if err != nil {
		t.Fatalf("New empty: %v", err)
	}
	// Calling Write on a no-op logger must not panic.
	l.Write(Entry{Host: "x", Tool: "y"})
	if err := l.Close(); err != nil {
		t.Errorf("Close on noop: %v", err)
	}
}
