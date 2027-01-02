//go:build linux || darwin

package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

func startDaemon(runDir string, bootTimeout time.Duration) (int32, error) {
	executable, err := os.Executable()
	if err != nil {
		return 0, err
	}
	logPath := filepath.Join(runDir, "vmhost.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()
	cmd := exec.Command(executable, "__vmhost", "--run-dir", runDir,
		"--boot-timeout", strconv.Itoa(int(bootTimeout.Seconds())))
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.Dir = runDir
	cmd.Env = append(os.Environ(), "PACA_HOME="+filepath.Dir(filepath.Dir(runDir)))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go func() { _ = cmd.Wait() }()
	return int32(cmd.Process.Pid), nil
}

func waitReady(runDir string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	readyPath := filepath.Join(runDir, run.ReadyName)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyPath); err == nil {
			return nil
		}
		state, err := run.Load(runDir)
		if err == nil && !state.IsAlive() {
			return fmt.Errorf("VM host exited during boot; log (%s): %s",
				filepath.Join(runDir, "vmhost.log"), logTail(filepath.Join(runDir, "vmhost.log"), 4000))
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("run did not become ready within %s; log: %s",
		timeout, logTail(filepath.Join(runDir, "vmhost.log"), 4000))
}

func logTail(path string, maxBytes int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > maxBytes {
		data = data[len(data)-maxBytes:]
	}
	return string(data)
}

func connectAgent(ctx context.Context, machine hypervisor.Machine, port uint32) (*guest.Client, error) {
	conn, err := machine.AgentConn(ctx, port, 60*time.Second)
	if err != nil {
		return nil, err
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		return nil, err
	}
	return client, nil
}

func waitForAgent(ctx context.Context, machine hypervisor.Machine, port uint32, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		conn, err := machine.AgentConn(ctx, port, time.Second)
		if err == nil {
			conn.Close()
			return nil
		}
		last = err
		time.Sleep(50 * time.Millisecond)
	}
	if last == nil {
		return fmt.Errorf("guest agent did not answer within %s", timeout)
	}
	return fmt.Errorf("guest agent did not answer within %s: %w", timeout, last)
}

func guestIsLinux(state run.State) bool {
	img, err := image.Load(state.ImageDirectory)
	return err == nil && img.Config.OS == "linux"
}

func prepareLinuxExecEnvironment(runDir string, input *protocol.ExecRequest) {
	state, err := run.Load(runDir)
	if err != nil {
		return
	}
	if !guestIsLinux(state) {
		return
	}
	if input.Environment == nil {
		input.Environment = guestEnvironment()
	} else if _, ok := input.Environment["PATH"]; !ok {
		input.Environment["PATH"] = guestEnvironment()["PATH"]
	}
}

func handleControl(conn net.Conn, machine hypervisor.Machine, runDir string, ctx context.Context, shutdown func()) {
	defer conn.Close()
	c := protocol.NewConn(conn)
	frame, err := c.ReadFrame()
	if err != nil {
		return
	}
	switch frame.Type {
	case protocol.FrameStatus:
		state, _ := run.Load(runDir)
		_ = c.WriteJSON(protocol.FrameStatus, protocol.StatusMessage{
			Name: state.Name, Image: state.Image, PID: state.PID,
			AgentPort: state.AgentPort, Running: machine.State() == "running",
			Ready: true, GuestIP: state.GuestIP,
		})
	case protocol.FrameStop:
		_ = c.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: 0})
		shutdown()
	case protocol.FrameExec:
		input := protocol.ExecRequest{}
		if err := json.Unmarshal(frame.Payload, &input); err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		prepareLinuxExecEnvironment(runDir, &input)
		agentConn, err := machine.AgentConn(ctx, statePort(runDir), 60*time.Second)
		if err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		agent, err := guest.Connect(agentConn, 10*time.Second)
		if err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		defer agent.Close()
		var once sync.Once
		startReader := func() {
			go func() {
				for {
					in, err := c.ReadFrame()
					if err != nil {
						agent.Close()
						return
					}
					switch in.Type {
					case protocol.FrameStdin:
						_ = agent.SendStdin(in.Payload)
					case protocol.FrameStdinEnd:
						_ = agent.CloseStdin()
					case protocol.FrameSignal:
						var message protocol.SignalMessage
						if json.Unmarshal(in.Payload, &message) == nil {
							_ = agent.SendSignal(message.Signal)
						}
					}
				}
			}()
		}
		status, err := agent.Exec(input, guest.ExecOptions{
			StdinOpen:  input.Stdin,
			Timeout:    24 * time.Hour,
			OnExecSent: func() { once.Do(startReader) },
			OnStdout: func(data []byte) {
				if writeErr := c.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: data}); writeErr != nil {
					agent.Close()
				}
			},
			OnStderr: func(data []byte) {
				if writeErr := c.WriteFrame(protocol.Frame{Type: protocol.FrameStderr, Payload: data}); writeErr != nil {
					agent.Close()
				}
			},
		})
		if err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		_ = c.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: status})
	}
}

func statePort(runDir string) uint32 {
	state, err := run.Load(runDir)
	if err != nil {
		return protocol.DefaultPort
	}
	return state.AgentPort
}

func signalNotify(ch chan<- os.Signal) {
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
}

// Find returns a run by name.
func Find(homeDir, name string) (run.State, error) {
	return run.Find(home.Runs(homeDir), name)
}

// Exec runs one command in an existing run.
func Exec(homeDir, name string, options ExecOptions) (int32, error) {
	state, err := Find(homeDir, name)
	if err != nil {
		return 0, err
	}
	if !state.IsAlive() {
		return 0, fmt.Errorf("run %q is not running; `paca ps` or `paca gc`", name)
	}
	if !state.IsReady() {
		return 0, fmt.Errorf("run %q is still booting", name)
	}
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return 0, fmt.Errorf("connect to run %q: %w", name, err)
	}
	defer client.Close()
	request := protocol.ExecRequest{
		Command:     options.Command,
		Cwd:         options.Cwd,
		Environment: options.Environment(),
		User:        options.User,
	}
	if request.Environment == nil && guestIsLinux(state) {
		request.Environment = guestEnvironment()
	}
	if options.Timeout <= 0 {
		options.Timeout = 24 * time.Hour
	}
	if options.OnSignal != nil {
		options.OnSignal(func(signal int32) error { return client.SendSignal(signal) })
	}
	return client.Exec(request, control.ExecOptions{
		Stdin:   options.Stdin,
		Timeout: options.Timeout,
		OnStdout: func(data []byte) {
			if options.Stdout != nil {
				_, _ = options.Stdout.Write(data)
			}
		},
		OnStderr: func(data []byte) {
			if options.Stderr != nil {
				_, _ = options.Stderr.Write(data)
			}
		},
	})
}

// List returns all runs.
func List(homeDir string) ([]ListEntry, []run.State, error) {
	states, err := run.List(home.Runs(homeDir))
	if err != nil {
		return nil, nil, err
	}
	if err := cleanupStaleSecretStaging(homeDir, states, false); err != nil {
		return nil, nil, err
	}
	if err := cleanupStaleSecretSources(homeDir, states, false); err != nil {
		return nil, nil, err
	}
	entries := make([]ListEntry, 0, len(states))
	visible := make([]run.State, 0, len(states))
	for _, state := range states {
		visible = append(visible, state)
		status := "stopped"
		pid := int32(0)
		if state.IsAlive() {
			pid = state.PID
			status = "running"
			if !state.IsReady() {
				status = "booting"
			}
		}
		var bundle *string
		if state.Bundle != "" {
			value := state.Bundle
			bundle = &value
		}
		entries = append(entries, ListEntry{
			ID: state.Name, PID: pid, Status: status, Bundle: bundle, Created: state.CreatedAt,
		})
	}
	return entries, visible, nil
}

// GC removes runs whose VM host is gone.
func GC(homeDir string, dryRun bool) error {
	states, err := run.List(home.Runs(homeDir))
	if err != nil {
		return err
	}
	for _, state := range states {
		if state.IsAlive() {
			continue
		}
		if dryRun {
			fmt.Printf("would remove %s\n", state.Name)
			continue
		}
		cleanupSecretStaging(state.RunDirectory)
		cleanupSecretSourceSpecs(state.RunDirectory)
		if err := os.RemoveAll(state.RunDirectory); err != nil {
			return err
		}
		fmt.Printf("removed %s\n", state.Name)
	}
	if err := cleanupStaleSecretStaging(homeDir, states, dryRun); err != nil {
		return err
	}
	if err := cleanupStaleSecretSources(homeDir, states, dryRun); err != nil {
		return err
	}
	if err := cleanupOrphanSnapshots(homeDir, dryRun); err != nil {
		return err
	}
	return nil
}

func splitRunPath(homeDir, value string) (string, string, bool) {
	index := strings.IndexByte(value, ':')
	if index <= 0 {
		return "", value, false
	}
	name, path := value[:index], value[index+1:]
	if path == "" || !run.ValidName(name) {
		return "", value, false
	}
	if _, err := run.Find(home.Runs(homeDir), name); err != nil {
		return "", value, false
	}
	return name, path, true
}

func execStatus(client *control.Client, script string) int32 {
	status, err := client.Exec(protocol.ExecRequest{
		Command:     []string{"/bin/sh", "-c", script},
		Environment: guestEnvironment(),
	}, control.ExecOptions{Timeout: 30 * time.Second})
	if err != nil {
		return 1
	}
	return status
}
