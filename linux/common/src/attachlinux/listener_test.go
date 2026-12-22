//go:build linux

package attachlinux

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupAttachRuntime(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "tu-attach-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove test runtime: %v", err)
		}
	})
	t.Setenv("XDG_RUNTIME_DIR", root)
	return root
}

func TestListenLocalPermissionsPeerAndCleanup(t *testing.T) {
	root := setupAttachRuntime(t)
	path := PipePath(os.Getpid(), 41)
	listener, err := ListenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	directoryInfo, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if directoryInfo.Mode().Perm() != 0700 {
		t.Fatalf("runtime directory mode = %o, want 700", directoryInfo.Mode().Perm())
	}
	if got, want := filepath.Dir(path), filepath.Join(root, "terminal-use"); got != want {
		t.Fatalf("runtime directory = %q, want %q", got, want)
	}
	socketInfo, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if socketInfo.Mode()&os.ModeSocket == 0 || socketInfo.Mode().Perm() != 0600 {
		t.Fatalf("socket mode = %v, want socket 0600", socketInfo.Mode())
	}
	uid, ok := fileOwner(socketInfo)
	if !ok || uid != uint32(os.Geteuid()) {
		t.Fatalf("socket owner = %d, want %d", uid, os.Geteuid())
	}

	accepted := make(chan net.Conn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- conn
	}()
	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-acceptErr:
		t.Fatal(err)
	case server := <-accepted:
		defer server.Close()
		if _, err = client.Write([]byte("ok")); err != nil {
			t.Fatal(err)
		}
		var buffer [2]byte
		if _, err = server.Read(buffer[:]); err != nil || string(buffer[:]) != "ok" {
			t.Fatalf("read accepted connection: %q, %v", buffer, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("accept timed out")
	}
	_ = client.Close()
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket remained after close: %v", err)
	}
	if err = listener.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

func TestListenLocalRefusesActiveAndForeignPaths(t *testing.T) {
	setupAttachRuntime(t)
	path := PipePath(os.Getpid(), 42)
	first, err := ListenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := ListenLocal(path); err == nil {
		_ = second.Close()
		t.Fatal("second listener replaced the active socket")
	} else if !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("unexpected active socket error: %v", err)
	}
	if _, err = ownedSocketIdentity(path); err != nil {
		t.Fatalf("active socket was removed: %v", err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if listener, err := ListenLocal(path); err == nil {
		_ = listener.Close()
		t.Fatal("listener replaced a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "keep" {
		t.Fatalf("regular file changed: %q, %v", data, err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}

	insecureDir := filepath.Join(filepath.Dir(path), "insecure")
	if err = os.Mkdir(insecureDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(insecureDir, 0755); err != nil {
		t.Fatal(err)
	}
	insecurePath := filepath.Join(insecureDir, "attach.sock")
	if listener, err := ListenLocal(insecurePath); err == nil {
		_ = listener.Close()
		t.Fatal("listener accepted a directory with mode 0755")
	}
	info, err := os.Lstat(insecureDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("existing directory mode changed to %o", info.Mode().Perm())
	}
}

func TestListenLocalCleansOwnedStaleSocket(t *testing.T) {
	setupAttachRuntime(t)
	path := PipePath(os.Getpid(), 43)
	if err := ensurePrivateDirectory(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err = stale.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(path); err != nil {
		t.Fatalf("stale socket missing: %v", err)
	}
	listener, err := ListenLocal(path)
	if err != nil {
		t.Fatalf("replace stale socket: %v", err)
	}
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("replacement socket remained: %v", err)
	}
}

func TestFindPipesFiltersIdAndCleansStale(t *testing.T) {
	setupAttachRuntime(t)
	wanted := PipePath(os.Getpid(), 51)
	other := PipePath(os.Getpid(), 52)
	first, err := ListenLocal(wanted)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ListenLocal(other)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	paths, err := FindPipes(51)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths[0] != wanted {
		t.Fatalf("FindPipes(51) = %q, want [%q]", paths, wanted)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	paths, err = FindPipes(51)
	if err != nil || len(paths) != 0 {
		t.Fatalf("FindPipes after close = %q, %v", paths, err)
	}

	stalePath := PipePath(os.Getpid(), 53)
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: stalePath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err = stale.Close(); err != nil {
		t.Fatal(err)
	}
	paths, err = FindPipes(53)
	if err != nil || len(paths) != 0 {
		t.Fatalf("FindPipes(stale) = %q, %v", paths, err)
	}
	if _, err = os.Lstat(stalePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale socket was not removed: %v", err)
	}
}

func TestPeerUIDPolicy(t *testing.T) {
	if err := validatePeerUID(1000, 1000); err != nil {
		t.Fatal(err)
	}
	if err := validatePeerUID(1001, 1000); err == nil {
		t.Fatal("accepted a different peer uid")
	}
}

func TestLocalSocketRejectsTraversalToInsecureDirectory(t *testing.T) {
	setupInsecureTraversal := func(t *testing.T) (string, string) {
		t.Helper()
		root := setupAttachRuntime(t)
		actual := filepath.Join(root, "actual")
		child := filepath.Join(actual, "child")
		if err := os.MkdirAll(child, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(actual, 0755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "link")
		if err := os.Symlink(child, link); err != nil {
			t.Fatal(err)
		}
		return link + string(os.PathSeparator) + ".." + string(os.PathSeparator), actual
	}

	t.Run("listen", func(t *testing.T) {
		prefix, actual := setupInsecureTraversal(t)
		path := prefix + "attach.sock"
		if listener, err := ListenLocal(path); err == nil {
			_ = listener.Close()
			t.Fatal("ListenLocal accepted a path traversing a symlink into directory mode 0755")
		}
		if _, err := os.Lstat(filepath.Join(actual, "attach.sock")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("insecure directory received a socket: %v", err)
		}
	})

	t.Run("dial", func(t *testing.T) {
		prefix, actual := setupInsecureTraversal(t)
		socket := filepath.Join(actual, "attach.sock")
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		listener.SetUnlinkOnClose(false)
		if err = os.Chmod(socket, 0600); err != nil {
			_ = listener.Close()
			t.Fatal(err)
		}
		defer func() {
			_ = listener.Close()
			_ = os.Remove(socket)
		}()
		path := prefix + "attach.sock"
		if _, err = validateLocalSocket(path); err == nil {
			t.Fatal("validateLocalSocket accepted a path traversing a symlink into directory mode 0755")
		}
	})
}
