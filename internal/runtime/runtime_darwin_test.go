//go:build darwin

package runtime

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/run"
)

func TestStableMAC(t *testing.T) {
	first := stableMAC("run:test")
	second := stableMAC("run:test")
	if first != second || len(strings.Split(first, ":")) != 6 {
		t.Fatalf("MACs = %q / %q", first, second)
	}
	parts := strings.Split(first, ":")
	firstByte, err := strconv.ParseUint(parts[0], 16, 8)
	if err != nil || firstByte&1 != 0 || firstByte&2 == 0 {
		t.Fatalf("MAC is not locally administered unicast: %q", first)
	}
	if stableMAC("run:other") == first {
		t.Fatal("different seeds produced the same MAC")
	}
}

func TestStaticAddressIsInPool(t *testing.T) {
	for _, seed := range []string{"run:a", "run:b", "run:c"} {
		address := staticAddress(seed)
		if !strings.HasPrefix(address, "192.168.64.") {
			t.Fatalf("address = %q", address)
		}
	}
}

func TestMacOSNetworkScript(t *testing.T) {
	script := macOSNetworkScript(guestNetworkIP, guestGatewayIP)
	if !strings.Contains(script, "/sbin/ifconfig en0 inet "+guestNetworkIP) ||
		!strings.Contains(script, "/sbin/route -n add -net default "+guestGatewayIP) ||
		!strings.Contains(script, "nameserver "+guestGatewayIP) {
		t.Fatalf("policy network script:\n%s", script)
	}
	legacy := macOSNetworkScript("192.168.64.201", "192.168.64.1")
	if !strings.Contains(legacy, "192.168.64.1") || strings.Contains(legacy, guestGatewayIP) {
		t.Fatalf("legacy network script:\n%s", legacy)
	}
}

func TestOpenVZNetworkPairCarriesDatagrams(t *testing.T) {
	host, guestFD, err := openVZNetworkPair()
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	defer unix.Close(guestFD)
	frame := []byte("paca-ethernet-frame")
	if _, err := unix.Write(guestFD, frame); err != nil {
		t.Fatal(err)
	}
	_ = host.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1500)
	n, err := host.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:n]) != string(frame) {
		t.Fatalf("datagram = %q, want %q", buf[:n], frame)
	}
}

func TestCreateRejectsPolicyWithoutNetwork(t *testing.T) {
	homeDir := t.TempDir()
	writeTestImageConfig(t, homeDir, "mac", `{"version":1,"os":"darwin","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":4294967296}`)
	_, err := Create(homeDir, "mac", CreateOptions{Name: "job", Network: "none", Policies: []string{"closed"}})
	if err == nil || !strings.Contains(err.Error(), "--network nat") {
		t.Fatalf("Create = %v", err)
	}
}

func TestPoolFillRejectsPolicy(t *testing.T) {
	err := PoolFill(t.TempDir(), "mac", CreateOptions{Network: "nat", Policies: []string{"closed"}}, 1)
	if err == nil || !strings.Contains(err.Error(), "--policy") {
		t.Fatalf("PoolFill = %v", err)
	}
}

func TestSplitRunPath(t *testing.T) {
	root := t.TempDir()
	state := run.NewState("job", "tahoe-base", "/images/tahoe-base",
		home.RunDir(root, "job"), 8080)
	if err := os.MkdirAll(state.RunDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	name, path, guest := splitRunPath(root, "job:/workspace/file")
	if !guest || name != "job" || path != "/workspace/file" {
		t.Fatalf("split = %q %q %v", name, path, guest)
	}
	if _, _, guest := splitRunPath(root, "/tmp/not-a-run"); guest {
		t.Fatal("host path was treated as a guest path")
	}
	if _, _, guest := splitRunPath(root, "missing:/tmp"); guest {
		t.Fatal("unknown run was treated as a guest path")
	}
	if got := filepath.Base(home.RunDir(root, "job")); got != "job" {
		t.Fatalf("run dir = %q", got)
	}
}
