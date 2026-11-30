package hostagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// DefaultAuditMaxBytes bounds the agent audit file before it is rotated once.
const DefaultAuditMaxBytes = int64(4 << 20)

// FileAuditor appends sanitized audit events as JSON lines to a local file.
// It is the default agent auditor: a denied operation must leave a record even
// when the API is unavailable.
type FileAuditor struct {
	path     string
	maxBytes int64

	mu    sync.Mutex
	size  int64
	ready bool
}

// NewFileAuditor creates the audit file (owner-only permissions) and returns an
// auditor that appends to it.
func NewFileAuditor(path string, maxBytes int64) (*FileAuditor, error) {
	if path == "" {
		return nil, errors.New("audit file path is required")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultAuditMaxBytes
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create audit directory: %w", err)
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open audit file: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("stat audit file: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close audit file: %w", err)
	}
	return &FileAuditor{path: path, maxBytes: maxBytes, size: info.Size(), ready: true}, nil
}

// Path returns the audit file path.
func (a *FileAuditor) Path() string { return a.path }

// Record appends one JSON line. The event contains only sanitized fields; a
// configuration byte or a secret value is never part of it.
func (a *FileAuditor) Record(event AuditEvent) error {
	line, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode audit event: %w", err)
	}
	line = append(line, '\n')

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.size+int64(len(line)) > a.maxBytes {
		if err := os.Rename(a.path, a.path+".1"); err != nil {
			return fmt.Errorf("rotate audit file: %w", err)
		}
		a.size = 0
	}
	file, err := os.OpenFile(a.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open audit file: %w", err)
	}
	if _, err := file.Write(line); err != nil {
		_ = file.Close()
		return fmt.Errorf("write audit event: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close audit file: %w", err)
	}
	a.size += int64(len(line))
	return nil
}
