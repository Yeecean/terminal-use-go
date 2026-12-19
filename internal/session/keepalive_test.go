package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"terminal-use-go/internal/terminal"
)

type keepAliveClock struct {
	nanos atomic.Int64
}

func newKeepAliveClock(at time.Time) *keepAliveClock {
	clock := &keepAliveClock{}
	clock.nanos.Store(at.UnixNano())
	return clock
}

func (c *keepAliveClock) Now() time.Time {
	return time.Unix(0, c.nanos.Load())
}

func newKeepAliveManager(t *testing.T, options Options) *Manager {
	t.Helper()
	manager, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	return manager
}

func keepAliveShell() string {
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	return "/bin/sh"
}

func keepAliveInteractiveConfig() terminal.Config {
	return terminal.Config{Shell: keepAliveShell()}
}

func keepAliveCommandConfig(command string) terminal.Config {
	return terminal.Config{Shell: keepAliveShell(), Command: &command}
}

func keepAliveExitConfig() terminal.Config {
	command := "exit 0"
	if runtime.GOOS == "windows" {
		command = "exit /b 0"
	}
	return keepAliveCommandConfig(command)
}

func keepAliveSideEffectConfig(path string) terminal.Config {
	if runtime.GOOS == "windows" {
		path = strings.ReplaceAll(path, "'", "''")
		command := fmt.Sprintf("Set-Content -LiteralPath '%s' -Value spawned", path)
		return terminal.Config{Shell: "powershell.exe", Command: &command}
	}
	quoted := "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	command := "printf spawned > " + quoted
	return keepAliveCommandConfig(command)
}

func keepAliveLiveIDs(manager *Manager) []int {
	sessions := manager.List()
	ids := make([]int, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	return ids
}

func keepAliveFindTombstone(manager *Manager, id int) (Tombstone, bool) {
	for _, tombstone := range manager.Tombstones() {
		if tombstone.ID == id {
			return tombstone, true
		}
	}
	return Tombstone{}, false
}

func waitKeepAliveDone(t *testing.T, term *terminal.Terminal) {
	t.Helper()
	select {
	case <-term.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("terminal did not exit")
	}
}

func waitKeepAliveTombstone(t *testing.T, manager *Manager, id int) Tombstone {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if tombstone, ok := keepAliveFindTombstone(manager, id); ok {
			return tombstone
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("session %d was not tombstoned: %+v", id, manager.Tombstones())
	return Tombstone{}
}

func waitKeepAliveFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("side effect did not create %s", path)
}

func requireKeepAliveIDs(t *testing.T, manager *Manager, want ...int) {
	t.Helper()
	got := keepAliveLiveIDs(manager)
	if len(got) != len(want) {
		t.Fatalf("live session ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("live session ids = %v, want %v", got, want)
		}
	}
}

func TestKeepAliveSweepProtectsInteractiveAndReclaimsCommands(t *testing.T) {
	interval := time.Duration(0)
	clock := newKeepAliveClock(time.Unix(1_700_000_000, 0))
	manager := newKeepAliveManager(t, Options{
		KeepAlive:          true,
		MaxSessions:        3,
		IdleKill:           time.Hour,
		TombstoneRetention: 24 * time.Hour,
		SweepInterval:      &interval,
		Now:                clock.Now,
	})
	interactive, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "interactive")
	if err != nil {
		t.Fatal(err)
	}
	command, err := manager.Create(context.Background(), keepAliveExitConfig(), "command")
	if err != nil {
		t.Fatal(err)
	}
	commandTerm, err := command.View()
	if err != nil {
		t.Fatal(err)
	}
	waitKeepAliveDone(t, commandTerm)
	time.Sleep(50 * time.Millisecond)

	manager.mu.Lock()
	manager.sessions[interactive.ID()].activity = clock.Now().Add(-2 * time.Hour)
	manager.sessions[command.ID()].activity = clock.Now().Add(-2 * time.Hour)
	manager.mu.Unlock()
	if err = manager.Sweep(); err != nil {
		t.Fatal(err)
	}

	requireKeepAliveIDs(t, manager, interactive.ID())
	interactiveTerm, err := interactive.View()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-interactiveTerm.Done():
		t.Fatal("keep-alive interactive session was closed by Sweep")
	default:
	}
	tombstone, ok := keepAliveFindTombstone(manager, command.ID())
	if !ok || tombstone.Reason != "idle-killed" {
		t.Fatalf("command tombstone = %+v, found=%v", tombstone, ok)
	}
}

func TestKeepAliveEvictsReclaimableAndRejectsFullProtectedCapacity(t *testing.T) {
	interval := time.Duration(0)
	clock := newKeepAliveClock(time.Unix(1_700_000_000, 0))
	manager := newKeepAliveManager(t, Options{
		KeepAlive:          true,
		MaxSessions:        2,
		IdleKill:           12 * time.Hour,
		TombstoneRetention: 24 * time.Hour,
		SweepInterval:      &interval,
		Now:                clock.Now,
	})
	protected, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "protected")
	if err != nil {
		t.Fatal(err)
	}
	reclaimable, err := manager.Create(context.Background(), keepAliveExitConfig(), "reclaimable")
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "replacement")
	if err != nil {
		t.Fatal(err)
	}

	requireKeepAliveIDs(t, manager, protected.ID(), replacement.ID())
	evicted, ok := keepAliveFindTombstone(manager, reclaimable.ID())
	if !ok || evicted.Reason != "evicted" {
		t.Fatalf("reclaimable tombstone = %+v, found=%v", evicted, ok)
	}
	protectedTerm, err := protected.View()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-protectedTerm.Done():
		t.Fatal("protected session was evicted")
	default:
	}

	sideEffect := filepath.Join(t.TempDir(), "full-capacity-side-effect.txt")
	if _, err = manager.Create(context.Background(), keepAliveSideEffectConfig(sideEffect), "blocked"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("full protected create error = %v, want ErrCapacity", err)
	} else if !strings.Contains(err.Error(), "protected by keep-alive") {
		t.Fatalf("full protected create error lacks explanation: %v", err)
	}
	if _, statErr := os.Stat(sideEffect); !os.IsNotExist(statErr) {
		t.Fatalf("blocked command produced a side effect: %v", statErr)
	}
	requireKeepAliveIDs(t, manager, protected.ID(), replacement.ID())
	if _, ok := keepAliveFindTombstone(manager, reclaimable.ID()); !ok {
		t.Fatal("failed create changed existing tombstones")
	}

	if err = manager.Destroy(protected.ID()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-protectedTerm.Done():
	default:
		t.Fatal("explicit Destroy did not close protected session")
	}
	command, err := manager.Create(context.Background(), keepAliveSideEffectConfig(sideEffect), "allowed")
	if err != nil {
		t.Fatal(err)
	}
	waitKeepAliveFile(t, sideEffect)
	commandTerm, err := command.View()
	if err != nil {
		t.Fatal(err)
	}
	replacementTerm, err := replacement.View()
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.Close(); err != nil {
		t.Fatal(err)
	}
	for _, term := range []*terminal.Terminal{commandTerm, replacementTerm} {
		select {
		case <-term.Done():
		default:
			t.Fatal("Close did not terminate keep-alive session")
		}
	}
}

func TestKeepAliveRevivalKeepsTombstoneWhenCapacityIsFull(t *testing.T) {
	interval := time.Duration(0)
	clock := newKeepAliveClock(time.Unix(1_700_000_000, 0))
	manager := newKeepAliveManager(t, Options{
		KeepAlive:          true,
		MaxSessions:        2,
		IdleKill:           12 * time.Hour,
		TombstoneRetention: 24 * time.Hour,
		SweepInterval:      &interval,
		Now:                clock.Now,
	})
	original, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "original")
	if err != nil {
		t.Fatal(err)
	}
	originalTerm, err := original.View()
	if err != nil {
		t.Fatal(err)
	}
	if err = originalTerm.TypeText(context.Background(), "exit\n"); err != nil {
		t.Fatal(err)
	}
	waitKeepAliveDone(t, originalTerm)
	originalTombstone := waitKeepAliveTombstone(t, manager, original.ID())
	if originalTombstone.Reason != "shell-exit" {
		t.Fatalf("original tombstone = %+v", originalTombstone)
	}

	second, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "second")
	if err != nil {
		t.Fatal(err)
	}
	third, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "third")
	if err != nil {
		t.Fatal(err)
	}
	requireKeepAliveIDs(t, manager, second.ID(), third.ID())
	secondTerm, err := second.View()
	if err != nil {
		t.Fatal(err)
	}
	thirdTerm, err := third.View()
	if err != nil {
		t.Fatal(err)
	}

	if revived, tomb, err := manager.Prepare(context.Background(), original.ID()); !errors.Is(err, ErrCapacity) || revived != nil || tomb != nil {
		t.Fatalf("Prepare at full protected capacity = (%v, %+v, %v), want ErrCapacity", revived, tomb, err)
	}
	afterFailure, ok := keepAliveFindTombstone(manager, original.ID())
	if !ok || afterFailure.Reason != originalTombstone.Reason || !afterFailure.At.Equal(originalTombstone.At) {
		t.Fatalf("failed revival changed tombstone: before=%+v after=%+v found=%v", originalTombstone, afterFailure, ok)
	}
	requireKeepAliveIDs(t, manager, second.ID(), third.ID())
	for _, term := range []*terminal.Terminal{secondTerm, thirdTerm} {
		select {
		case <-term.Done():
			t.Fatal("failed revival closed a protected session")
		default:
		}
	}

	if err = manager.Destroy(third.ID()); err != nil {
		t.Fatal(err)
	}
	reclaimable, err := manager.Create(context.Background(), keepAliveExitConfig(), "reclaimable")
	if err != nil {
		t.Fatal(err)
	}
	requireKeepAliveIDs(t, manager, second.ID(), reclaimable.ID())
	revived, tombstone, err := manager.Prepare(context.Background(), original.ID())
	if err != nil {
		t.Fatal(err)
	}
	if tombstone == nil || tombstone.Reason != "shell-exit" || revived == nil || revived.ID() != original.ID() {
		t.Fatalf("revival = (%v, %+v, %v)", revived, tombstone, err)
	}
	requireKeepAliveIDs(t, manager, original.ID(), second.ID())
	evicted, ok := keepAliveFindTombstone(manager, reclaimable.ID())
	if !ok || evicted.Reason != "evicted" {
		t.Fatalf("revival did not evict reclaimable session: %+v found=%v", evicted, ok)
	}
	if _, ok = keepAliveFindTombstone(manager, original.ID()); ok {
		t.Fatal("revived session retained its old tombstone")
	}
	revivedTerm, err := revived.View()
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.Close(); err != nil {
		t.Fatal(err)
	}
	for _, term := range []*terminal.Terminal{revivedTerm, secondTerm} {
		select {
		case <-term.Done():
		default:
			t.Fatal("Close did not terminate revived or protected session")
		}
	}
}

func TestKeepAliveOptionsZeroKeepsLegacyPolicy(t *testing.T) {
	interval := time.Duration(0)
	clock := newKeepAliveClock(time.Unix(1_700_000_000, 0))
	manager := newKeepAliveManager(t, Options{
		MaxSessions:        2,
		IdleKill:           time.Hour,
		TombstoneRetention: 24 * time.Hour,
		SweepInterval:      &interval,
		Now:                clock.Now,
	})
	first, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "second")
	if err != nil {
		t.Fatal(err)
	}
	third, err := manager.Create(context.Background(), keepAliveInteractiveConfig(), "third")
	if err != nil {
		t.Fatal(err)
	}
	requireKeepAliveIDs(t, manager, second.ID(), third.ID())
	evicted, ok := keepAliveFindTombstone(manager, first.ID())
	if !ok || evicted.Reason != "evicted" {
		t.Fatalf("legacy eviction tombstone = %+v, found=%v", evicted, ok)
	}
	if err = manager.Destroy(second.ID()); err != nil {
		t.Fatal(err)
	}
	command, err := manager.Create(context.Background(), keepAliveExitConfig(), "idle-command")
	if err != nil {
		t.Fatal(err)
	}
	commandTerm, err := command.View()
	if err != nil {
		t.Fatal(err)
	}
	waitKeepAliveDone(t, commandTerm)
	time.Sleep(50 * time.Millisecond)
	manager.mu.Lock()
	manager.sessions[command.ID()].activity = clock.Now().Add(-2 * time.Hour)
	manager.mu.Unlock()
	if err = manager.Sweep(); err != nil {
		t.Fatal(err)
	}
	requireKeepAliveIDs(t, manager, third.ID())
	idle, ok := keepAliveFindTombstone(manager, command.ID())
	if !ok || idle.Reason != "idle-killed" {
		t.Fatalf("legacy idle tombstone = %+v, found=%v", idle, ok)
	}
}
