//go:build windows

package run

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// readStateFile opens run.json with FILE_SHARE_DELETE so an atomic rename can
// replace it while another process is reading it. os.ReadFile does not request
// delete sharing, which makes concurrent reads and replacements fail with a
// sharing violation on Windows.
func readStateFile(path string) ([]byte, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()
	return io.ReadAll(file)
}
