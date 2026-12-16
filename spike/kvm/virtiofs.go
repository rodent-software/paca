//go:build linux && amd64

package main

// A modern virtio-mmio virtio-fs front-end backed by a virtiofsd vhost-user
// daemon. This is the second device in the direct-KVM spike: the guest's
// virtio_fs driver mounts the Paca rootfs through the same virtiofsd process
// that Cloud Hypervisor uses.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	virtioIDFS             = 26
	virtioMMIODefaultVSock = 0xfeb00000
	virtioMMIODefaultFS    = 0xfeb01000
	vhostUserVersion       = 1
	vhostUserReplyMask     = 1 << 2
	vhostUserNeedReply     = 1 << 3

	vhostUserGetFeatures     = 1
	vhostUserSetFeatures     = 2
	vhostUserSetOwner        = 3
	vhostUserSetMemTable     = 5
	vhostUserSetVringNum     = 8
	vhostUserSetVringAddr    = 9
	vhostUserSetVringBase    = 10
	vhostUserSetVringKick    = 12
	vhostUserSetVringCall    = 13
	vhostUserGetProtocolFeat = 15
	vhostUserSetProtocolFeat = 16
	vhostUserSetVringEnable  = 18

	vhostUserProtocolMQ       = 1 << 0
	vhostUserProtocolReplyAck = 1 << 3
	vhostUserProtocolConfig   = 1 << 9
	vhostUserFeatureProtocol  = 1 << 30
	virtioFeatureVersion1     = 1 << 32

	vhostUserVringFlagNoIndirect = 0
	virtioFSQueueHiprio          = 0
	virtioFSQueueRequest         = 1
	virtioFSQueueCount           = 2
	virtioFSQueueMax             = 256
	virtioFSConfigSize           = 40
)

type fsConfig struct {
	SharedDir  string
	Tag        string
	ReadOnly   bool
	VirtioFSD  string
	SocketPath string
}

type vhostQueue struct {
	num         uint16
	desc        uint64
	avail       uint64
	used        uint64
	ready       bool
	initialized bool
}

type virtioFSDevice struct {
	mem     []byte
	memBase uint64
	memFD   int
	vmFd    int
	base    uint64
	irq     uint32
	tag     string

	mu                sync.Mutex
	deviceFeaturesSel uint32
	driverFeatures    [2]uint32
	driverFeaturesSel uint32
	queueSel          uint32
	queues            [virtioFSQueueCount]vhostQueue
	status            uint32
	interruptStatus   uint32
	irqLevel          bool
	config            [virtioFSConfigSize]byte
	driverOKSent      bool

	vhost *vhostUserClient

	kickFD    [virtioFSQueueCount]int
	callFD    [virtioFSQueueCount]int
	wakeFD    int
	wg        sync.WaitGroup
	closed    bool
	closeOnce sync.Once
}

func newVirtioFSDevice(mem []byte, memFD, vmFd int, base uint64, irq uint32, tag string, socketPath string) (*virtioFSDevice, error) {
	if base == 0 {
		base = virtioMMIODefaultFS
	}
	if irq == 0 {
		irq = 6
	}
	if tag == "" {
		tag = "paca-root"
	}
	d := &virtioFSDevice{
		mem:     mem,
		memBase: uint64(uintptr(unsafe.Pointer(&mem[0]))),
		memFD:   memFD,
		vmFd:    vmFd,
		base:    base,
		irq:     irq,
		tag:     tag,
	}
	for i := 0; i < virtioFSQueueCount; i++ {
		d.kickFD[i] = -1
		d.callFD[i] = -1
	}
	d.wakeFD = -1
	copy(d.config[:36], []byte(tag))
	binary.LittleEndian.PutUint32(d.config[36:40], 1) // num_request_queues
	for i := 0; i < virtioFSQueueCount; i++ {
		kick, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
		if err != nil {
			d.closeFDs()
			return nil, fmt.Errorf("virtio-fs kick eventfd: %w", err)
		}
		call, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
		if err != nil {
			_ = unix.Close(kick)
			d.closeFDs()
			return nil, fmt.Errorf("virtio-fs call eventfd: %w", err)
		}
		d.kickFD[i] = kick
		d.callFD[i] = call
	}
	wake, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
	if err != nil {
		d.closeFDs()
		return nil, fmt.Errorf("virtio-fs wake eventfd: %w", err)
	}
	d.wakeFD = wake
	client, err := dialVhostUser(socketPath)
	if err != nil {
		d.closeFDs()
		return nil, err
	}
	d.vhost = client
	if err := d.handshake(); err != nil {
		_ = client.Close()
		d.closeFDs()
		return nil, err
	}
	d.wg.Add(1)
	go d.pollCalls()
	return d, nil
}

func (d *virtioFSDevice) closeFDs() {
	for i := 0; i < virtioFSQueueCount; i++ {
		if d.kickFD[i] >= 0 {
			_ = unix.Close(d.kickFD[i])
			d.kickFD[i] = -1
		}
		if d.callFD[i] >= 0 {
			_ = unix.Close(d.callFD[i])
			d.callFD[i] = -1
		}
	}
	if d.wakeFD >= 0 {
		_ = unix.Close(d.wakeFD)
		d.wakeFD = -1
	}
}

func (d *virtioFSDevice) Close() error {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		d.mu.Unlock()
		if d.wakeFD >= 0 {
			var buf [8]byte
			binary.LittleEndian.PutUint64(buf[:], 1)
			_, _ = unix.Write(d.wakeFD, buf[:])
		}
		d.wg.Wait()
		if d.vhost != nil {
			_ = d.vhost.Close()
		}
		d.closeFDs()
	})
	return nil
}

func (d *virtioFSDevice) pollCalls() {
	defer d.wg.Done()
	fds := []unix.PollFd{
		{Fd: int32(d.callFD[0]), Events: unix.POLLIN},
		{Fd: int32(d.callFD[1]), Events: unix.POLLIN},
		{Fd: int32(d.wakeFD), Events: unix.POLLIN},
	}
	for {
		for i := range fds {
			fds[i].Revents = 0
		}
		_, err := unix.Poll(fds, -1)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return
		}
		if fds[2].Revents != 0 {
			return
		}
		triggered := false
		for i := 0; i < virtioFSQueueCount; i++ {
			if fds[i].Revents&(unix.POLLIN|unix.POLLERR|unix.POLLHUP) != 0 {
				drainEventfd(d.callFD[i])
				triggered = true
			}
		}
		if triggered {
			d.mu.Lock()
			if !d.closed {
				d.interruptStatus |= 1
				d.setIRQLocked(true)
			}
			d.mu.Unlock()
		}
	}
}

func drainEventfd(fd int) {
	var buf [8]byte
	for {
		_, err := unix.Read(fd, buf[:])
		if err == nil || errors.Is(err, unix.EINTR) {
			continue
		}
		return
	}
}

func (d *virtioFSDevice) setIRQLocked(assert bool) {
	if d.vmFd < 0 {
		return
	}
	want := uint32(0)
	if assert {
		want = 1
	}
	if d.irqLevel == (want != 0) {
		return
	}
	level := kvmIRQLevel{Irq: d.irq, Level: want}
	if _, err := ioctlPtr(uintptr(d.vmFd), kvmIRQLine, unsafe.Pointer(&level)); err == nil {
		d.irqLevel = want != 0
	} else {
		if assert {
			vec := uint32(0x20 + d.irq)
			if _, err := ioctlPtr(uintptr(d.vmFd), kvmSetInterruptV, unsafe.Pointer(&vec)); err == nil {
				d.irqLevel = true
			}
		} else {
			d.irqLevel = false
		}
	}
}

func (d *virtioFSDevice) inRange(addr, size uint64) bool {
	return addr >= d.base && addr+size <= d.base+virtioMMIORegionSize && addr+size >= addr
}

func (d *virtioFSDevice) handleMMIO(offset uint64, data []byte, write bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	if offset < 0x100 {
		d.handleRegisterLocked(offset, data, write)
	} else {
		d.handleConfigLocked(offset-0x100, data, write)
	}
}

func (d *virtioFSDevice) handleConfigLocked(offset uint64, data []byte, write bool) {
	if write {
		return
	}
	for i := range data {
		pos := offset + uint64(i)
		if pos < uint64(len(d.config)) {
			data[i] = d.config[pos]
		} else {
			data[i] = 0
		}
	}
}

func (d *virtioFSDevice) handleRegisterLocked(offset uint64, data []byte, write bool) {
	if len(data) == 0 {
		return
	}
	if !write {
		var value uint32
		switch offset {
		case 0x000:
			value = virtioMMIOMagic
		case 0x004:
			value = virtioMMIOVersion
		case 0x008:
			value = virtioIDFS
		case 0x00c:
			value = virtioVendorID
		case 0x010:
			switch d.deviceFeaturesSel {
			case 0:
				value = 0
			case 1:
				value = 1 // VIRTIO_F_VERSION_1
			}
		case 0x020:
			if d.driverFeaturesSel < 2 {
				value = d.driverFeatures[d.driverFeaturesSel]
			}
		case 0x034:
			if d.queueSel < virtioFSQueueCount {
				value = virtioFSQueueMax
			}
		case 0x044:
			if d.queueSel < virtioFSQueueCount && d.queues[d.queueSel].ready {
				value = 1
			}
		case 0x060:
			value = d.interruptStatus
		case 0x070:
			value = d.status
		case 0x0fc:
			value = 0
		case 0x080:
			if d.queueSel < virtioFSQueueCount {
				value = uint32(d.queues[d.queueSel].desc)
			}
		case 0x084:
			if d.queueSel < virtioFSQueueCount {
				value = uint32(d.queues[d.queueSel].desc >> 32)
			}
		case 0x090:
			if d.queueSel < virtioFSQueueCount {
				value = uint32(d.queues[d.queueSel].avail)
			}
		case 0x094:
			if d.queueSel < virtioFSQueueCount {
				value = uint32(d.queues[d.queueSel].avail >> 32)
			}
		case 0x0a0:
			if d.queueSel < virtioFSQueueCount {
				value = uint32(d.queues[d.queueSel].used)
			}
		case 0x0a4:
			if d.queueSel < virtioFSQueueCount {
				value = uint32(d.queues[d.queueSel].used >> 32)
			}
		}
		putUintLE(data, value)
		return
	}

	value := getUintLE(data)
	switch offset {
	case 0x014:
		d.deviceFeaturesSel = value
	case 0x020:
		if d.driverFeaturesSel < 2 {
			d.driverFeatures[d.driverFeaturesSel] = value
		}
	case 0x024:
		d.driverFeaturesSel = value
	case 0x030:
		d.queueSel = value
	case 0x038:
		if d.queueSel < virtioFSQueueCount {
			q := &d.queues[d.queueSel]
			if value == 0 || value > virtioFSQueueMax || value&(value-1) != 0 {
				return
			}
			q.num = uint16(value)
			q.ready = false
			q.initialized = false
		}
	case 0x044:
		if d.queueSel < virtioFSQueueCount && value != 0 {
			d.queues[d.queueSel].ready = true
			if err := d.setupQueueLocked(int(d.queueSel)); err != nil {
				fmt.Fprintf(os.Stderr, "spike: virtio-fs queue %d setup: %v\n", d.queueSel, err)
			}
		} else if d.queueSel < virtioFSQueueCount {
			d.queues[d.queueSel].ready = false
		}
	case 0x050:
		if value < virtioFSQueueCount && d.queues[value].ready {
			if d.kickFD[value] >= 0 {
				var buf [8]byte
				binary.LittleEndian.PutUint64(buf[:], 1)
				_, _ = unix.Write(d.kickFD[value], buf[:])
			}
		}
	case 0x064:
		d.interruptStatus &^= value
		if d.interruptStatus == 0 {
			d.setIRQLocked(false)
		}
	case 0x070:
		if value == 0 {
			d.status = 0
			d.interruptStatus = 0
			d.setIRQLocked(false)
			d.deviceFeaturesSel = 0
			d.driverFeaturesSel = 0
			d.driverFeatures = [2]uint32{}
			d.queueSel = 0
			d.driverOKSent = false
		} else {
			d.status = value
			if value&virtioStatusDRIVEROK != 0 && !d.driverOKSent {
				d.driverOKSent = true
				for i := 0; i < virtioFSQueueCount; i++ {
					if d.queues[i].ready && d.queues[i].initialized {
						d.enableQueueLocked(i)
					}
				}
			}
		}
	case 0x080:
		if d.queueSel < virtioFSQueueCount {
			q := &d.queues[d.queueSel]
			q.desc = (q.desc & 0xffffffff00000000) | uint64(value)
		}
	case 0x084:
		if d.queueSel < virtioFSQueueCount {
			q := &d.queues[d.queueSel]
			q.desc = (q.desc & 0xffffffff) | uint64(value)<<32
		}
	case 0x090:
		if d.queueSel < virtioFSQueueCount {
			q := &d.queues[d.queueSel]
			q.avail = (q.avail & 0xffffffff00000000) | uint64(value)
		}
	case 0x094:
		if d.queueSel < virtioFSQueueCount {
			q := &d.queues[d.queueSel]
			q.avail = (q.avail & 0xffffffff) | uint64(value)<<32
		}
	case 0x0a0:
		if d.queueSel < virtioFSQueueCount {
			q := &d.queues[d.queueSel]
			q.used = (q.used & 0xffffffff00000000) | uint64(value)
		}
	case 0x0a4:
		if d.queueSel < virtioFSQueueCount {
			q := &d.queues[d.queueSel]
			q.used = (q.used & 0xffffffff) | uint64(value)<<32
		}
	}
}

func (d *virtioFSDevice) setupQueueLocked(index int) error {
	q := &d.queues[index]
	if q.initialized {
		return nil
	}
	if q.num == 0 || q.desc == 0 || q.avail == 0 || q.used == 0 {
		return errors.New("queue addresses or size not set")
	}
	if q.desc >= uint64(len(d.mem)) || q.avail >= uint64(len(d.mem)) || q.used >= uint64(len(d.mem)) {
		return errors.New("queue address outside guest RAM")
	}
	if err := d.vhost.setVringNum(index, q.num); err != nil {
		return err
	}
	if err := d.vhost.setVringBase(index, 0); err != nil {
		return err
	}
	descAddr := d.memBase + q.desc
	availAddr := d.memBase + q.avail
	usedAddr := d.memBase + q.used
	if err := d.vhost.setVringAddr(index, descAddr, availAddr, usedAddr); err != nil {
		return err
	}
	if err := d.vhost.setVringFile(vhostUserSetVringKick, index, d.kickFD[index]); err != nil {
		return err
	}
	if err := d.vhost.setVringFile(vhostUserSetVringCall, index, d.callFD[index]); err != nil {
		return err
	}
	q.initialized = true
	if d.status&virtioStatusDRIVEROK != 0 {
		d.enableQueueLocked(index)
	}
	return nil
}

func (d *virtioFSDevice) enableQueueLocked(index int) {
	if err := d.vhost.setVringEnable(index, 1); err != nil {
		fmt.Fprintf(os.Stderr, "spike: virtio-fs enable queue %d: %v\n", index, err)
	}
}

func (d *virtioFSDevice) handshake() error {
	features, err := d.vhost.getFeatures()
	if err != nil {
		return err
	}
	protocol, err := d.vhost.getProtocolFeatures()
	if err != nil {
		return err
	}
	if protocol&vhostUserProtocolReplyAck == 0 {
		return fmt.Errorf("virtiofsd lacks VHOST_USER_PROTOCOL_F_REPLY_ACK (protocol features %#x)", protocol)
	}
	if err := d.vhost.setProtocolFeatures(vhostUserProtocolReplyAck); err != nil {
		return err
	}
	// Keep only the virtio 1.0 feature; VHOST_USER_F_PROTOCOL_FEATURES stays a
	// frontend/backend-only bit and must not be exposed to the guest.
	const hostFeatures = vhostUserFeatureProtocol | virtioFeatureVersion1
	if features&virtioFeatureVersion1 == 0 {
		return fmt.Errorf("virtiofsd lacks VIRTIO_F_VERSION_1 (features %#x)", features)
	}
	if err := d.vhost.setFeatures(hostFeatures); err != nil {
		return err
	}
	if err := d.vhost.setOwner(); err != nil {
		return err
	}
	return d.vhost.setMemTable(uint64(len(d.mem)), d.memBase, d.memFD)
}

// startVirtioFSDForSpike starts the host virtiofsd process and waits for its
// vhost-user socket. The returned cleanup terminates it and removes the
// socket.
func startVirtioFSDForSpike(cfg *fsConfig) (socket string, cleanup func(), err error) {
	if cfg.SocketPath != "" {
		socket = cfg.SocketPath
		return socket, func() {}, nil
	}
	binary := cfg.VirtioFSD
	if binary == "" {
		switch {
		case fileExists("/usr/libexec/virtiofsd"):
			binary = "/usr/libexec/virtiofsd"
		case fileExists("/usr/lib/qemu/virtiofsd"):
			binary = "/usr/lib/qemu/virtiofsd"
		default:
			binary = "virtiofsd"
		}
	}
	resolved, err := exec.LookPath(binary)
	if err != nil {
		return "", nil, fmt.Errorf("virtiofsd not found: %w", err)
	}
	if cfg.SharedDir == "" {
		return "", nil, errors.New("virtio-fs requires a shared directory")
	}
	socket = fmt.Sprintf("%s/paca-spike-vfs-%d.sock", os.TempDir(), os.Getpid())
	_ = os.Remove(socket)
	args := []string{
		"--socket-path", socket,
		"--shared-dir", cfg.SharedDir,
		"--cache=auto",
		"--sandbox=none",
		"--xattr",
	}
	if cfg.ReadOnly {
		args = append(args, "--readonly")
	}
	logPath := fmt.Sprintf("%s/paca-spike-virtiofsd-%d.log", os.TempDir(), os.Getpid())
	logFile, err := os.Create(logPath)
	if err != nil {
		return "", nil, err
	}
	cmd := exec.Command(resolved, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return "", nil, fmt.Errorf("start virtiofsd: %w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	cleanupProcess := func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		}
		_ = logFile.Close()
		_ = os.Remove(socket)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			return socket, cleanupProcess, nil
		}
		select {
		case <-done:
			cleanupProcess()
			return "", nil, fmt.Errorf("virtiofsd exited before creating %s", socket)
		default:
		}
		if time.Now().After(deadline) {
			cleanupProcess()
			return "", nil, fmt.Errorf("virtiofsd socket %s did not appear", socket)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

type vhostUserClient struct {
	conn     *net.UnixConn
	mu       sync.Mutex
	replyAck bool
}

func dialVhostUser(socket string) (*vhostUserClient, error) {
	addr := &net.UnixAddr{Name: socket, Net: "unix"}
	conn, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		return nil, fmt.Errorf("connect virtiofsd vhost-user %s: %w", socket, err)
	}
	return &vhostUserClient{conn: conn}, nil
}

func (c *vhostUserClient) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *vhostUserClient) get(req uint32) ([]byte, []int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.writeMsg(req, vhostUserVersion, nil, nil); err != nil {
		return nil, nil, err
	}
	return c.readReply(req)
}

func (c *vhostUserClient) set(req uint32, payload []byte, fds []int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	flags := uint32(vhostUserVersion)
	if c.replyAck {
		flags |= vhostUserNeedReply
	}
	if err := c.writeMsg(req, flags, payload, fds); err != nil {
		return err
	}
	if !c.replyAck {
		return nil
	}
	reply, _, err := c.readReply(req)
	if err != nil {
		return err
	}
	if len(reply) >= 8 {
		if code := int64(binary.LittleEndian.Uint64(reply[:8])); code != 0 {
			return fmt.Errorf("vhost-user request %d failed: %d", req, code)
		}
	}
	return nil
}

func (c *vhostUserClient) writeMsg(req, flags uint32, payload []byte, fds []int) error {
	msg := make([]byte, 12+len(payload))
	binary.LittleEndian.PutUint32(msg[0:4], req)
	binary.LittleEndian.PutUint32(msg[4:8], flags)
	binary.LittleEndian.PutUint32(msg[8:12], uint32(len(payload)))
	copy(msg[12:], payload)
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	defer c.conn.SetWriteDeadline(time.Time{})
	var oob []byte
	if len(fds) > 0 {
		oob = unix.UnixRights(fds...)
	}
	n, _, err := c.conn.WriteMsgUnix(msg, oob, nil)
	if err != nil {
		return fmt.Errorf("vhost-user write request %d: %w", req, err)
	}
	if n < len(msg) {
		if _, err := c.conn.Write(msg[n:]); err != nil {
			return fmt.Errorf("vhost-user write request %d payload: %w", req, err)
		}
	}
	return nil
}

func (c *vhostUserClient) readReply(wantReq uint32) ([]byte, []int, error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer c.conn.SetReadDeadline(time.Time{})
	var header [12]byte
	got := 0
	var fds []int
	oob := make([]byte, 256)
	for got < len(header) {
		n, oobn, _, _, err := c.conn.ReadMsgUnix(header[got:], oob)
		if err != nil {
			return nil, nil, fmt.Errorf("vhost-user read reply header: %w", err)
		}
		if oobn > 0 {
			msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
			if err == nil {
				for i := range msgs {
					if rights, err := unix.ParseUnixRights(&msgs[i]); err == nil {
						fds = append(fds, rights...)
					}
				}
			}
			oob = make([]byte, 256)
		}
		got += n
		if n == 0 {
			return nil, nil, io.ErrUnexpectedEOF
		}
	}
	req := binary.LittleEndian.Uint32(header[0:4])
	flags := binary.LittleEndian.Uint32(header[4:8])
	size := binary.LittleEndian.Uint32(header[8:12])
	if req != wantReq {
		return nil, nil, fmt.Errorf("vhost-user reply request %d, want %d", req, wantReq)
	}
	if flags&vhostUserReplyMask == 0 {
		return nil, nil, fmt.Errorf("vhost-user reply for %d lacks REPLY flag (%#x)", req, flags)
	}
	payload := make([]byte, size)
	if size > 0 {
		if _, err := io.ReadFull(c.conn, payload); err != nil {
			return nil, nil, fmt.Errorf("vhost-user read reply payload: %w", err)
		}
	}
	return payload, fds, nil
}

func (c *vhostUserClient) getFeatures() (uint64, error) {
	payload, _, err := c.get(vhostUserGetFeatures)
	if err != nil {
		return 0, err
	}
	if len(payload) < 8 {
		return 0, errors.New("vhost-user GET_FEATURES short reply")
	}
	return binary.LittleEndian.Uint64(payload[:8]), nil
}

func (c *vhostUserClient) getProtocolFeatures() (uint64, error) {
	payload, _, err := c.get(vhostUserGetProtocolFeat)
	if err != nil {
		return 0, err
	}
	if len(payload) < 8 {
		return 0, errors.New("vhost-user GET_PROTOCOL_FEATURES short reply")
	}
	return binary.LittleEndian.Uint64(payload[:8]), nil
}

func (c *vhostUserClient) setProtocolFeatures(features uint64) error {
	var payload [8]byte
	binary.LittleEndian.PutUint64(payload[:], features)
	c.replyAck = true
	if err := c.set(vhostUserSetProtocolFeat, payload[:], nil); err != nil {
		c.replyAck = false
		return err
	}
	c.replyAck = features&vhostUserProtocolReplyAck != 0
	return nil
}

func (c *vhostUserClient) setFeatures(features uint64) error {
	var payload [8]byte
	binary.LittleEndian.PutUint64(payload[:], features)
	return c.set(vhostUserSetFeatures, payload[:], nil)
}

func (c *vhostUserClient) setOwner() error {
	return c.set(vhostUserSetOwner, nil, nil)
}

type vhostMemRegion struct {
	guestPhys uint64
	size      uint64
	userAddr  uint64
	mmapOff   uint64
}

func (c *vhostUserClient) setMemTable(size, userAddr uint64, fd int) error {
	payload := make([]byte, 8+32)
	binary.LittleEndian.PutUint32(payload[0:4], 1) // nregions
	binary.LittleEndian.PutUint32(payload[4:8], 0)
	binary.LittleEndian.PutUint64(payload[8:16], 0)         // guest_phys_addr
	binary.LittleEndian.PutUint64(payload[16:24], size)     // memory_size
	binary.LittleEndian.PutUint64(payload[24:32], userAddr) // userspace_addr
	binary.LittleEndian.PutUint64(payload[32:40], 0)        // mmap_offset
	return c.set(vhostUserSetMemTable, payload, []int{fd})
}

func (c *vhostUserClient) setVringNum(index int, num uint16) error {
	var payload [8]byte
	binary.LittleEndian.PutUint32(payload[0:4], uint32(index))
	binary.LittleEndian.PutUint32(payload[4:8], uint32(num))
	return c.set(vhostUserSetVringNum, payload[:], nil)
}

func (c *vhostUserClient) setVringBase(index int, base uint16) error {
	var payload [8]byte
	binary.LittleEndian.PutUint32(payload[0:4], uint32(index))
	binary.LittleEndian.PutUint32(payload[4:8], uint32(base))
	return c.set(vhostUserSetVringBase, payload[:], nil)
}

func (c *vhostUserClient) setVringAddr(index int, desc, avail, used uint64) error {
	payload := make([]byte, 40)
	binary.LittleEndian.PutUint32(payload[0:4], uint32(index))
	binary.LittleEndian.PutUint32(payload[4:8], 0) // flags
	binary.LittleEndian.PutUint64(payload[8:16], desc)
	binary.LittleEndian.PutUint64(payload[16:24], used)
	binary.LittleEndian.PutUint64(payload[24:32], avail)
	binary.LittleEndian.PutUint64(payload[32:40], 0) // log_guest_addr
	return c.set(vhostUserSetVringAddr, payload, nil)
}

func (c *vhostUserClient) setVringFile(req uint32, index, fd int) error {
	var payload [8]byte
	binary.LittleEndian.PutUint32(payload[0:4], uint32(index))
	binary.LittleEndian.PutUint32(payload[4:8], uint32(fd))
	return c.set(req, payload[:], []int{fd})
}

func (c *vhostUserClient) setVringEnable(index int, enable uint32) error {
	var payload [8]byte
	binary.LittleEndian.PutUint32(payload[0:4], uint32(index))
	binary.LittleEndian.PutUint32(payload[4:8], enable)
	return c.set(vhostUserSetVringEnable, payload[:], nil)
}
