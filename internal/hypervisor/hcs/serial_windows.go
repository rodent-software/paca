//go:build windows

package hcs

import (
	"io"
	"os"
	"sync"
	"time"

	winio "github.com/Microsoft/go-winio"
)

// serialCapture owns the host end of an HCS Linux COM0 named pipe and writes
// the guest serial log. Capturing starts after HCS start and stops before the
// compute system is removed so Windows can delete the run directory.
type serialCapture struct {
	mu   sync.Mutex
	conn io.ReadWriteCloser
	file *os.File
	done chan struct{}
	once sync.Once
}

func startSerialCapture(pipeName, path string) *serialCapture {
	capture := &serialCapture{done: make(chan struct{})}
	if pipeName == "" || path == "" {
		close(capture.done)
		return capture
	}
	go func() {
		defer close(capture.done)
		var conn io.ReadWriteCloser
		for attempt := 0; attempt < 50; attempt++ {
			timeout := 200 * time.Millisecond
			candidate, err := winio.DialPipe(pipeName, &timeout)
			if err == nil {
				conn = candidate
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if conn == nil {
			return
		}
		file, err := os.Create(path)
		if err != nil {
			_ = conn.Close()
			return
		}
		capture.mu.Lock()
		capture.conn = conn
		capture.file = file
		capture.mu.Unlock()
		_, _ = io.Copy(file, conn)
		_ = file.Close()
	}()
	return capture
}

func (c *serialCapture) Close() {
	if c == nil {
		return
	}
	c.once.Do(func() {
		c.mu.Lock()
		conn := c.conn
		file := c.file
		c.conn = nil
		c.file = nil
		c.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
		if file != nil {
			_ = file.Close()
		}
	})
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
	}
}
