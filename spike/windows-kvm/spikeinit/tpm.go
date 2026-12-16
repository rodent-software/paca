//go:build linux && amd64

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"time"

	"golang.org/x/sys/unix"
)

const (
	guestTPMBase = uint64(0x90000000)
	guestTPMSize = 0x5000

	guestTPMRegAccess = 0x00
	guestTPMRegSTS    = 0x18
	guestTPMRegFIFO   = 0x24

	guestTPMSTSValid        = 0x80
	guestTPMSTSCommandReady = 0x40
	guestTPMSTSGo           = 0x20
	guestTPMSTSDataAvail    = 0x10
	guestTPMSTSDataExpect   = 0x08
)

type guestTPM struct {
	mem []byte
}

func openGuestTPM() (*guestTPM, error) {
	fd, err := unix.Open("/dev/mem", unix.O_RDWR|unix.O_SYNC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/mem: %w", err)
	}
	mem, err := unix.Mmap(fd, int64(guestTPMBase), guestTPMSize, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	_ = unix.Close(fd)
	if err != nil {
		return nil, fmt.Errorf("mmap TPM TIS %#x: %w", guestTPMBase, err)
	}
	return &guestTPM{mem: mem}, nil
}

func (t *guestTPM) close() {
	if t == nil || t.mem == nil {
		return
	}
	_ = unix.Munmap(t.mem)
	t.mem = nil
}

func (t *guestTPM) read8(off int) byte {
	v := t.mem[off]
	runtime.KeepAlive(t.mem)
	return v
}

func (t *guestTPM) write8(off int, v byte) {
	t.mem[off] = v
	runtime.KeepAlive(t.mem)
}

func (t *guestTPM) write32(off int, v uint32) {
	binary.LittleEndian.PutUint32(t.mem[off:off+4], v)
	runtime.KeepAlive(t.mem)
}

func (t *guestTPM) waitStatus(mask uint32, want bool, what string) error {
	deadline := time.Now().Add(3 * time.Second)
	for {
		sts := uint32(t.read8(guestTPMRegSTS))
		if (sts&mask != 0) == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("TPM %s timeout: STS=%#x mask=%#x want=%v", what, sts, mask, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func (t *guestTPM) access() byte {
	return t.read8(guestTPMRegAccess)
}

func (t *guestTPM) prepareLocality() error {
	deadline := time.Now().Add(2 * time.Second)
	for {
		access := t.access()
		if access&0x80 != 0 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("TPM access not valid: %#x", access)
		}
		time.Sleep(time.Millisecond)
	}
	t.write8(guestTPMRegAccess, 0x02) // REQUEST_USE
	deadline = time.Now().Add(2 * time.Second)
	for {
		access := t.access()
		if access&0x20 != 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("TPM locality not granted: %#x", access)
		}
		time.Sleep(time.Millisecond)
	}
}

func (t *guestTPM) transact(cmd []byte) ([]byte, error) {
	// Reset to command-ready, then write the command one byte at a time.
	t.write32(guestTPMRegSTS, guestTPMSTSCommandReady)
	if err := t.waitStatus(guestTPMSTSCommandReady, true, "command-ready"); err != nil {
		return nil, err
	}
	for _, b := range cmd {
		t.write8(guestTPMRegFIFO, b)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		sts := uint32(t.read8(guestTPMRegSTS))
		if sts&guestTPMSTSValid != 0 && sts&guestTPMSTSDataExpect == 0 {
			break
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("TPM command write timeout: STS=%#x", sts)
		}
		time.Sleep(time.Millisecond)
	}
	t.write32(guestTPMRegSTS, guestTPMSTSGo)
	if err := t.waitStatus(guestTPMSTSValid|guestTPMSTSDataAvail, true, "data-available"); err != nil {
		return nil, err
	}
	hdr := make([]byte, 10)
	for i := range hdr {
		hdr[i] = t.read8(guestTPMRegFIFO)
	}
	if hdr[0] != 0x80 || hdr[1] != 0x01 {
		return nil, fmt.Errorf("TPM response tag %02x%02x", hdr[0], hdr[1])
	}
	size := int(binary.BigEndian.Uint32(hdr[2:6]))
	if size < len(hdr) || size > 4096 {
		return nil, fmt.Errorf("TPM response size %d", size)
	}
	resp := make([]byte, size)
	copy(resp, hdr)
	for i := len(hdr); i < size; i++ {
		resp[i] = t.read8(guestTPMRegFIFO)
	}
	t.write32(guestTPMRegSTS, guestTPMSTSCommandReady)
	return resp, nil
}

func responseCode(resp []byte) uint32 {
	if len(resp) < 10 {
		return 0xffffffff
	}
	return binary.BigEndian.Uint32(resp[6:10])
}

func checkTPM() error {
	tpm, err := openGuestTPM()
	if err != nil {
		return err
	}
	defer tpm.close()
	if err := tpm.prepareLocality(); err != nil {
		return err
	}
	// TPM2_Startup(CLEAR); swtpm may have auto-started it already (rc 0x100).
	startup := []byte{0x80, 0x01, 0x00, 0x00, 0x00, 0x0c, 0x00, 0x00, 0x01, 0x44, 0x00, 0x00}
	resp, err := tpm.transact(startup)
	if err != nil {
		return fmt.Errorf("TPM2_Startup: %w", err)
	}
	if rc := responseCode(resp); rc != 0 && rc != 0x100 {
		return fmt.Errorf("TPM2_Startup response code %#x", rc)
	}
	// TPM2_GetCapability(TPM_CAP_TPM_PROPERTIES, TPM_PT_MANUFACTURER, 1).
	getCap := []byte{
		0x80, 0x01, 0x00, 0x00, 0x00, 0x16,
		0x00, 0x00, 0x01, 0x7a,
		0x00, 0x00, 0x00, 0x06,
		0x00, 0x00, 0x01, 0x05,
		0x00, 0x00, 0x00, 0x01,
	}
	resp, err = tpm.transact(getCap)
	if err != nil {
		return fmt.Errorf("TPM2_GetCapability: %w", err)
	}
	if rc := responseCode(resp); rc != 0 {
		return fmt.Errorf("TPM2_GetCapability response code %#x", rc)
	}
	if !bytes.Contains(resp, []byte("IBM\x00")) {
		return errors.New("TPM2_GetCapability did not return the IBM manufacturer property")
	}
	return nil
}
