//go:build linux && amd64

package kvm

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/hypervisor"
)

func windowsTestSpec() hypervisor.Spec {
	return hypervisor.Spec{
		Directory:   "/tmp/paca-win-run",
		CPUCount:    4,
		MemoryBytes: 6 << 30,
		Network:     "nat",
		KVM: &hypervisor.KVMConfig{
			GuestCID: 42,
			Windows: &hypervisor.KVMWindowsConfig{
				DiskPath:         "/tmp/paca-win-run/disk.qcow2",
				DiskFormat:       "qcow2",
				EFIVarsPath:      "/tmp/paca-win-run/efivars.fd",
				FirmwareCodePath: "/usr/share/OVMF/OVMF_CODE_4M.secboot.fd",
				SecureBoot:       true,
				VTPM:             true,
				TPMStateDir:      "/tmp/paca-win-run/vtpm",
				QEMUPath:         "/usr/bin/qemu-system-x86_64",
				SwtpmPath:        "/usr/bin/swtpm",
			},
		},
	}
}

func TestQEMUWindowsArgs(t *testing.T) {
	spec := windowsTestSpec()
	args := strings.Join(qemuWindowsArgs(spec), " ")
	for _, want := range []string{
		"-accel kvm",
		"-machine q35,smm=on",
		"-cpu host",
		"-smp 4",
		"-m 6144",
		"-serial file:/tmp/paca-win-run/serial.log",
		"-qmp unix:/tmp/paca-win-run/qmp.sock,server=on,wait=off",
		"-drive if=pflash,format=raw,readonly=on,unit=0,file=/usr/share/OVMF/OVMF_CODE_4M.secboot.fd",
		"-drive if=pflash,format=raw,unit=1,file=/tmp/paca-win-run/efivars.fd",
		"-drive file=/tmp/paca-win-run/disk.qcow2,format=qcow2,if=none,id=disk0",
		"-device virtio-blk-pci,drive=disk0,bootindex=1",
		"-device vhost-vsock-pci,guest-cid=42",
		"-global driver=cfi.pflash01,property=secure,value=on",
		"-chardev socket,id=chrtpm,path=/tmp/paca-win-run/vtpm/swtpm.sock",
		"-tpmdev emulator,id=tpm0,chardev=chrtpm",
		"-device tpm-tis,tpmdev=tpm0",
		"-netdev user,id=net0,net=192.168.127.0/24,host=192.168.127.254,dhcpstart=192.168.127.2",
		"-device virtio-net-pci,netdev=net0",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("qemu args missing %q\nargs: %s", want, args)
		}
	}

	spec.Network = "none"
	spec.KVM.Windows.SecureBoot = false
	spec.KVM.Windows.VTPM = false
	args = strings.Join(qemuWindowsArgs(spec), " ")
	if strings.Contains(args, "smm=on") || strings.Contains(args, "pflash01,property=secure") {
		t.Errorf("non-secure-boot args contain secure boot options: %s", args)
	}
	if strings.Contains(args, "chrtpm") || strings.Contains(args, "tpm-tis") {
		t.Errorf("non-vTPM args contain TPM options: %s", args)
	}
	if strings.Contains(args, "-netdev") || strings.Contains(args, "virtio-net") {
		t.Errorf("network none args contain a NIC: %s", args)
	}
}

func TestQEMUWindowsNewMachineValidation(t *testing.T) {
	spec := windowsTestSpec()
	if _, err := newQEMUWindowsMachine(windowsTestSpec()); err != nil {
		t.Fatalf("valid Windows spec rejected: %v", err)
	}

	bad := windowsTestSpec()
	bad.Directory = ""
	if _, err := newQEMUWindowsMachine(bad); err == nil {
		t.Fatal("empty directory accepted")
	}

	bad = windowsTestSpec()
	bad.Shares = []hypervisor.Share{{HostPath: "/tmp", Tag: "data"}}
	if _, err := newQEMUWindowsMachine(bad); err == nil || !strings.Contains(err.Error(), "--share") {
		t.Fatalf("share error = %v", err)
	}

	bad = windowsTestSpec()
	bad.Network = "bridge"
	if _, err := newQEMUWindowsMachine(bad); err == nil || !strings.Contains(err.Error(), "network") {
		t.Fatalf("network error = %v", err)
	}

	bad = windowsTestSpec()
	bad.KVM.Windows.DiskFormat = "qcow"
	if _, err := newQEMUWindowsMachine(bad); err == nil || !strings.Contains(err.Error(), "disk format") {
		t.Fatalf("disk format error = %v", err)
	}

	bad = windowsTestSpec()
	bad.KVM.Windows.VTPM = true
	bad.KVM.Windows.SwtpmPath = ""
	if _, err := newQEMUWindowsMachine(bad); err == nil || !strings.Contains(err.Error(), "swtpm") {
		t.Fatalf("vTPM missing swtpm error = %v", err)
	}

	spec = windowsTestSpec()
	spec.KVM.GuestCID = 0
	t.Setenv("PACA_GUEST_CID", "1234")
	m, err := newQEMUWindowsMachine(spec)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.(*qemuWindowsMachine).spec.KVM.GuestCID; got != 1234 {
		t.Fatalf("guest CID = %d, want 1234", got)
	}
}

func TestQMPQuit(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "qmp.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		if _, err := io.WriteString(conn, `{"QMP":{"version":{"qemu":{"major":10}}}}`+"\n"); err != nil {
			done <- err
			return
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			done <- err
			return
		}
		if !strings.Contains(line, "qmp_capabilities") {
			done <- fmt.Errorf("first QMP command = %q", line)
			return
		}
		if _, err := io.WriteString(conn, `{"return":{}}`+"\n"); err != nil {
			done <- err
			return
		}
		line, err = reader.ReadString('\n')
		if err != nil {
			done <- err
			return
		}
		if !strings.Contains(line, `"execute":"quit"`) {
			done <- fmt.Errorf("second QMP command = %q", line)
			return
		}
		done <- nil
	}()
	if err := qmpQuit(sock); err != nil {
		t.Fatalf("qmpQuit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("QMP server did not receive quit")
	}
}
