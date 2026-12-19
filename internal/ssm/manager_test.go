package ssm

import (
	"context"
	"net"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/victorruiz/ssm-manager/internal/awscli"
)

type fakeLauncher struct {
	stopped *atomic.Bool
	done    chan error
	starts  *atomic.Int32
}

func (f fakeLauncher) SessionCommand(context.Context, Spec) (*exec.Cmd, error) {
	return exec.Command("true"), nil
}

func (f fakeLauncher) StartBackground(context.Context, Spec) (*Process, error) {
	if f.starts != nil {
		f.starts.Add(1)
	}
	return awscli.NewBackgroundSession(42, time.Now(), f.done, func() error {
		f.stopped.Store(true)
		return nil
	}), nil
}

func TestManagerKillIsIndividual(t *testing.T) {
	t.Parallel()
	firstStopped := &atomic.Bool{}
	secondStopped := &atomic.Bool{}
	firstDone := make(chan error, 1)
	secondDone := make(chan error, 1)
	manager := NewManager(fakeLauncher{stopped: firstStopped, done: firstDone})
	if _, err := manager.Start(context.Background(), "one", Spec{Type: "port-forward"}); err != nil {
		t.Fatal(err)
	}
	manager.launcher = fakeLauncher{stopped: secondStopped, done: secondDone}
	if _, err := manager.Start(context.Background(), "two", Spec{Type: "port-forward"}); err != nil {
		t.Fatal(err)
	}

	if err := manager.Kill("one"); err != nil {
		t.Fatal(err)
	}
	if !firstStopped.Load() || secondStopped.Load() {
		t.Fatalf("Kill(one): first=%v second=%v", firstStopped.Load(), secondStopped.Load())
	}
}

func TestManagerStartRejectsBusyLocalPort(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	starts := &atomic.Int32{}
	manager := NewManager(fakeLauncher{stopped: &atomic.Bool{}, done: make(chan error), starts: starts})
	_, err = manager.Start(context.Background(), "one", Spec{Type: "port-forward", LocalPort: port})
	if err == nil {
		t.Fatal("Start with busy local port succeeded")
	}
	if starts.Load() != 0 {
		t.Fatal("launcher called despite busy local port")
	}
}

func TestManagerStartRejectsLocalPortUsedBySession(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	starts := &atomic.Int32{}
	manager := NewManager(fakeLauncher{stopped: &atomic.Bool{}, done: make(chan error), starts: starts})
	spec := Spec{Type: "remote-host", InstanceID: "i-abc", Host: "db.internal", RemotePort: 5432, LocalPort: port}
	if _, err := manager.Start(context.Background(), "one", spec); err != nil {
		t.Fatal(err)
	}
	_, err = manager.Start(context.Background(), "two", spec)
	if err == nil || !strings.Contains(err.Error(), "i-abc (db.internal:5432)") {
		t.Fatalf("second Start error = %v", err)
	}
	if starts.Load() != 1 {
		t.Fatalf("launcher called %d times, want 1", starts.Load())
	}
}
