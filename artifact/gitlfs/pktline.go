package gitlfs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	pktData  = -1
	pktFlush = 0
	pktDelim = 1
	pktEnd   = 2
	pktErr   = 3
	pktMax   = 65516
)

var errLFSProtocol = errors.New("lfs: protocol error")

type pktConn struct {
	in  *bufio.Writer
	out *bufio.Reader
}

func newPktConn(r io.Reader, w io.Writer) *pktConn {
	return &pktConn{
		in:  bufio.NewWriterSize(w, 64<<10),
		out: bufio.NewReaderSize(r, 64<<10),
	}
}

func (p *pktConn) pkt(s string) error {
	if len(s) > pktMax {
		return fmt.Errorf("%w: packet of %d bytes", errLFSProtocol, len(s))
	}
	_, err := fmt.Fprintf(p.in, "%04x%s\n", len(s)+5, s)
	return err
}

func (p *pktConn) data(b []byte) error {
	for len(b) > 0 {
		n := len(b)
		if n > pktMax {
			n = pktMax
		}
		if _, err := fmt.Fprintf(p.in, "%04x", n+4); err != nil {
			return err
		}
		if _, err := p.in.Write(b[:n]); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func (p *pktConn) delim() error {
	_, err := p.in.WriteString("0001")
	return err
}

func (p *pktConn) flush() error {
	if _, err := p.in.WriteString("0000"); err != nil {
		return err
	}
	return p.in.Flush()
}

func (p *pktConn) next() ([]byte, int, error) {
	var header [4]byte
	if _, err := io.ReadFull(p.out, header[:]); err != nil {
		return nil, 0, err
	}
	n, err := strconv.ParseUint(string(header[:]), 16, 16)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: bad packet header %q", errLFSProtocol, header)
	}
	switch n {
	case pktFlush, pktDelim, pktEnd, pktErr:
		return nil, int(n), nil
	}
	if n < 4 {
		return nil, 0, fmt.Errorf("%w: short packet %d", errLFSProtocol, n)
	}
	data := make([]byte, n-4)
	if _, err := io.ReadFull(p.out, data); err != nil {
		return nil, 0, err
	}
	return data, pktData, nil
}

func (p *pktConn) readStatus() (int, []string, error) {
	code, err := p.readStatusCode()
	if err != nil {
		return 0, nil, err
	}
	lines, err := p.readLines()
	return code, lines, err
}

func (p *pktConn) readStatusCode() (int, error) {
	data, kind, err := p.next()
	if err != nil {
		return 0, err
	}
	if kind != pktData {
		return 0, fmt.Errorf("%w: expected a status line", errLFSProtocol)
	}
	line := strings.TrimRight(string(data), "\n")
	value, ok := strings.CutPrefix(line, "status ")
	if !ok {
		return 0, fmt.Errorf("%w: expected a status line, got %q", errLFSProtocol, line)
	}
	code, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%w: bad status line %q", errLFSProtocol, line)
	}
	return code, nil
}

// readStatusData reads a status with arguments and a delimiter. A successful
// response leaves the payload unread; the returned reader consumes data packets
// until the flush that ends the response. An error response reads and returns
// its detail lines.
func (p *pktConn) readStatusData() (int, []string, io.Reader, error) {
	code, err := p.readStatusCode()
	if err != nil {
		return 0, nil, nil, err
	}
	var args []string
	for {
		data, kind, err := p.next()
		if err != nil {
			return 0, nil, nil, err
		}
		switch kind {
		case pktDelim:
			if code/100 == 2 {
				return code, args, &pktDataReader{p: p}, nil
			}
			lines, _ := p.readLines()
			return code, args, nil, statusError{Code: code, Lines: lines}
		case pktData:
			args = append(args, strings.TrimRight(string(data), "\n"))
		case pktFlush:
			return code, args, nil, statusError{Code: code, Lines: args}
		default:
			return 0, nil, nil, fmt.Errorf("%w: unexpected packet %d in status", errLFSProtocol, kind)
		}
	}
}

func (p *pktConn) readLines() ([]string, error) {
	var lines []string
	for {
		data, kind, err := p.next()
		if err != nil {
			return nil, err
		}
		switch kind {
		case pktFlush:
			return lines, nil
		case pktData:
			lines = append(lines, strings.TrimRight(string(data), "\n"))
		}
	}
}

func (p *pktConn) expect() ([]string, error) {
	code, lines, err := p.readStatus()
	if err != nil {
		return nil, err
	}
	if code/100 != 2 {
		return nil, statusError{Code: code, Lines: lines}
	}
	return lines, nil
}

type pktDataReader struct {
	p    *pktConn
	buf  []byte
	done bool
}

func (r *pktDataReader) Read(b []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.done {
			return 0, io.EOF
		}
		data, kind, err := r.p.next()
		if err != nil {
			return 0, err
		}
		switch kind {
		case pktFlush:
			r.done = true
			return 0, io.EOF
		case pktData:
			r.buf = data
		}
	}
	n := copy(b, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

type pktDataWriter struct {
	p *pktConn
}

func (w pktDataWriter) Write(b []byte) (int, error) {
	if err := w.p.data(b); err != nil {
		return 0, err
	}
	return len(b), nil
}

type statusError struct {
	Code  int
	Lines []string
}

func (e statusError) Error() string {
	if len(e.Lines) == 0 {
		return fmt.Sprintf("LFS server returned %d", e.Code)
	}
	return fmt.Sprintf("LFS server returned %d: %s", e.Code, strings.Join(e.Lines, "; "))
}
