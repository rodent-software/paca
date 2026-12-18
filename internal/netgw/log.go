// Package netgw is Paca's host-side L3/L4 policy gateway for user-mode guest
// networks. It terminates guest TCP/UDP in a gVisor netstack, enforces
// netpolicy decisions on the host, proxies allowed flows and writes a per-run
// decision log.
package netgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Event is one line in the per-run network.jsonl log.
type Event struct {
	Version       int    `json:"v"`
	Time          string `json:"ts"`
	Run           string `json:"run,omitempty"`
	Event         string `json:"event"`
	Action        string `json:"action"`
	Proto         string `json:"proto,omitempty"`
	DestinationIP string `json:"dst_ip,omitempty"`
	Port          uint16 `json:"port,omitempty"`
	Reason        string `json:"reason,omitempty"`
	Rule          string `json:"rule,omitempty"`
	Layer         string `json:"layer,omitempty"`
	Policy        string `json:"policy,omitempty"`
	Error         string `json:"error,omitempty"`
}

// Logger appends JSONL events to a per-run log with a bounded size.
type Logger struct {
	mu       sync.Mutex
	file     *os.File
	path     string
	run      string
	policy   string
	maxBytes int64
	size     int64
}

// OpenLogger creates a bounded JSONL decision logger for a policy run.
func OpenLogger(path, run, policy string) (*Logger, error) {
	return newLogger(path, run, policy, 0)
}

func newLogger(path, run, policy string, maxBytes int64) (*Logger, error) {
	if path == "" {
		return &Logger{run: run, policy: policy}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	_ = file.Chmod(0o600)
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = 16 << 20
	}
	return &Logger{file: file, path: path, run: run, policy: policy, maxBytes: maxBytes, size: info.Size()}, nil
}

// Log appends one decision event.
func (l *Logger) Log(event Event) { l.log(event) }

func (l *Logger) log(event Event) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if event.Version == 0 {
		event.Version = 1
	}
	if event.Time == "" {
		event.Time = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if event.Run == "" {
		event.Run = l.run
	}
	if event.Policy == "" {
		event.Policy = l.policy
	}
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	data = append(data, '\n')
	if l.file == nil {
		return
	}
	if l.size+int64(len(data)) > l.maxBytes {
		if l.rotate() != nil {
			return
		}
	}
	n, err := l.file.Write(data)
	if err == nil {
		l.size += int64(n)
	}
}

func (l *Logger) rotate() error {
	_ = l.file.Close()
	backup := l.path + ".1"
	_ = os.Remove(backup)
	if err := os.Rename(l.path, backup); err != nil && !os.IsNotExist(err) {
		return err
	}
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_ = file.Chmod(0o600)
	l.file = file
	l.size = 0
	return nil
}

// Close closes the log file.
func (l *Logger) Close() error { return l.close() }

func (l *Logger) close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}
