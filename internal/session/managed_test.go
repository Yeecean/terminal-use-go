package session

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"terminal-use-go/internal/terminal"
)

func managedProcessSpec(command string) terminal.ProcessSpec {
	if runtime.GOOS == "windows" {
		return terminal.ProcessSpec{
			Executable:  "cmd.exe",
			Args:        []string{"/d", "/c", command},
			Cols:        80,
			Rows:        24,
			Interactive: true,
		}
	}
	return terminal.ProcessSpec{
		Executable:  "/bin/sh",
		Args:        []string{"-c", command},
		Cols:        80,
		Rows:        24,
		Interactive: true,
	}
}

func managedLongProcessSpec() terminal.ProcessSpec {
	if runtime.GOOS == "windows" {
		return managedProcessSpec("ping -n 100 127.0.0.1 >nul")
	}
	return managedProcessSpec("while :; do sleep 1; done")
}

func managedCreate(spec terminal.ProcessSpec) ManagedCreate {
	return ManagedCreate{
		Label:    "managed",
		Kind:     KindManagedSSH,
		Restart:  RestartNever,
		Process:  spec,
		Identity: ManagedIdentity{Alias: "test-host", AuthType: "key"},
	}
}

func newManagedTestManager(t *testing.T, options Options) *Manager {
	t.Helper()
	manager, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	return manager
}

func waitManagedState(t *testing.T, manager *Manager, id int, want State) Descriptor {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, descriptor := range manager.List() {
			if descriptor.ID == id && descriptor.State == want {
				return descriptor
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("session %d did not reach state %v: %+v", id, want, manager.List())
	return Descriptor{}
}

func TestCreateManagedUsesProcessSpecAndIdentityWithoutSecrets(t *testing.T) {
	manager := newManagedTestManager(t, Options{})
	session, err := manager.CreateManaged(context.Background(), managedCreate(managedProcessSpec("printf managed-created")))
	if err != nil {
		t.Fatal(err)
	}
	term, err := session.View()
	if err != nil {
		t.Fatal(err)
	}
	if term.IsCommand() {
		t.Fatal("managed process was classified as a command")
	}
	if got := manager.List(); len(got) != 1 || got[0].Kind != KindManagedSSH || got[0].State != StateConnecting {
		t.Fatalf("managed descriptor=%+v", got)
	}
	if _, err = term.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitManagedState(t, manager, session.ID(), StateDisconnected)
	if err = session.Use(context.Background(), func(*terminal.Terminal) error { return nil }); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("input after exit=%v", err)
	}
}

func TestCreateManagedCloseCleansProcess(t *testing.T) {
	manager := newManagedTestManager(t, Options{})
	session, err := manager.CreateManaged(context.Background(), managedCreate(managedLongProcessSpec()))
	if err != nil {
		t.Fatal(err)
	}
	term, err := session.View()
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-term.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("managed process was not reaped after destroy")
	}
}

func TestCreateManagedSharesCapacityAndKeepAlive(t *testing.T) {
	interval := time.Duration(0)
	clock := newKeepAliveClock(time.Unix(1_700_000_000, 0))
	manager := newKeepAliveManager(t, Options{KeepAlive: true, MaxSessions: 1, IdleKill: time.Hour, SweepInterval: &interval, Now: clock.Now})
	managed, err := manager.CreateManaged(context.Background(), managedCreate(managedLongProcessSpec()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager.Create(context.Background(), terminal.Config{}, "ordinary"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("capacity error=%v", err)
	}
	manager.mu.Lock()
	manager.sessions[managed.ID()].activity = clock.Now().Add(-2 * time.Hour)
	manager.mu.Unlock()
	if err = manager.Sweep(); err != nil {
		t.Fatal(err)
	}
	if len(manager.List()) != 1 {
		t.Fatalf("keep-alive managed session was swept: %+v", manager.List())
	}
}

func TestCreateManagedIdleRetiresWithoutRevival(t *testing.T) {
	interval := time.Duration(0)
	clock := newKeepAliveClock(time.Unix(1_700_000_000, 0))
	manager := newManagedTestManager(t, Options{MaxSessions: 1, IdleKill: time.Hour, SweepInterval: &interval, Now: clock.Now})
	managed, err := manager.CreateManaged(context.Background(), managedCreate(managedLongProcessSpec()))
	if err != nil {
		t.Fatal(err)
	}
	term, err := managed.View()
	if err != nil {
		t.Fatal(err)
	}
	manager.mu.Lock()
	manager.sessions[managed.ID()].activity = clock.Now().Add(-2 * time.Hour)
	manager.mu.Unlock()
	if err = manager.Sweep(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-term.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("idle managed process was not reaped")
	}
	if _, _, err = manager.Prepare(context.Background(), managed.ID()); !errors.Is(err, ErrNotRestartable) {
		t.Fatalf("idle managed revival=%v", err)
	}
}

func TestCreateManagedCancellationWhileQueued(t *testing.T) {
	manager := newManagedTestManager(t, Options{})
	if err := manager.acquireCreate(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { manager.createGate <- struct{}{} }()
	var started atomic.Bool
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := manager.CreateManaged(ctx, ManagedCreate{
		Kind:    KindManagedSSH,
		Restart: RestartNever,
		Start: func(context.Context) (*terminal.Terminal, func() error, error) {
			started.Store(true)
			return nil, nil, errors.New("must not start")
		},
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued managed create=%v", err)
	}
	if started.Load() {
		t.Fatal("cancelled managed create started a process")
	}
}
