package attach

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	privateDirectoryMode = 0700
	privateSocketMode    = 0600
)

var socketName = regexp.MustCompile(`^terminal-use-([0-9]+)-([0-9]+)$`)

type socketIdentity struct {
	dev uint64
	ino uint64
	uid uint32
}

type ownedUnixListener struct {
	*net.UnixListener
	path     string
	identity socketIdentity
	once     sync.Once
	closeErr error
}

func PipePath(pid, id int) string {
	return filepath.Join(localRuntimeDir(), fmt.Sprintf("terminal-use-%d-%d", pid, id))
}

func localRuntimeDir() string {
	if root, ok := privateRuntimeBase(); ok {
		return filepath.Join(root, "terminal-use")
	}
	return filepath.Join("/tmp", fmt.Sprintf("terminal-use-%d", os.Geteuid()))
}

func privateRuntimeBase() (string, bool) {
	root := os.Getenv("XDG_RUNTIME_DIR")
	if root == "" || !filepath.IsAbs(root) {
		return "", false
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	uid, ok := fileOwner(info)
	if !ok || uid != uint32(os.Geteuid()) || info.Mode().Perm() != privateDirectoryMode {
		return "", false
	}
	return root, true
}

func ensurePrivateDirectory(path string) error {
	if err := os.Mkdir(path, privateDirectoryMode); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return validatePrivateDirectory(path)
}

func validatePrivateDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("attach runtime path %s is not a directory", path)
	}
	uid, ok := fileOwner(info)
	if !ok || uid != uint32(os.Geteuid()) {
		return fmt.Errorf("attach runtime directory %s is not owned by the current user", path)
	}
	if info.Mode().Perm() != privateDirectoryMode {
		return fmt.Errorf("attach runtime directory %s must have mode 0700", path)
	}
	return nil
}

func fileOwner(info os.FileInfo) (uint32, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return stat.Uid, true
}

func socketIdentityOf(info os.FileInfo) (socketIdentity, error) {
	if info.Mode()&os.ModeSocket == 0 {
		return socketIdentity{}, errors.New("not a Unix domain socket")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return socketIdentity{}, errors.New("socket ownership is unavailable")
	}
	return socketIdentity{dev: uint64(stat.Dev), ino: uint64(stat.Ino), uid: stat.Uid}, nil
}

func ownedSocketIdentity(path string) (socketIdentity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return socketIdentity{}, err
	}
	identity, err := socketIdentityOf(info)
	if err != nil {
		return socketIdentity{}, err
	}
	if identity.uid != uint32(os.Geteuid()) {
		return socketIdentity{}, errors.New("attach socket is owned by another user")
	}
	return identity, nil
}

func validateLocalSocket(path string) error {
	if err := validatePrivateDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	if _, err := ownedSocketIdentity(path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm() != privateSocketMode {
		return fmt.Errorf("attach socket %s must have mode 0600", path)
	}
	return nil
}

func clearStaleSocket(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	identity, err := ownedSocketIdentity(path)
	if err != nil {
		return fmt.Errorf("refusing to replace existing attach path %s: %w", path, err)
	}
	conn, dialErr := net.DialTimeout("unix", path, 150*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		return fmt.Errorf("attach socket is already in use: %s", path)
	}
	if errors.Is(dialErr, syscall.ENOENT) {
		return nil
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return fmt.Errorf("check attach socket %s: %w", path, dialErr)
	}
	return removeSocketIfIdentity(path, identity)
}

func removeSocketIfIdentity(path string, expected socketIdentity) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	actual, err := socketIdentityOf(info)
	if err != nil {
		return fmt.Errorf("refusing to remove attach path %s: %w", path, err)
	}
	if actual != expected || actual.uid != uint32(os.Geteuid()) {
		return fmt.Errorf("refusing to remove replaced attach path %s", path)
	}
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func ListenLocal(path string) (net.Listener, error) {
	directory := filepath.Dir(path)
	if err := ensurePrivateDirectory(directory); err != nil {
		return nil, err
	}
	if err := clearStaleSocket(path); err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	info, err := os.Lstat(path)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	identity, err := socketIdentityOf(info)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	if err = os.Chmod(path, privateSocketMode); err != nil {
		_ = listener.Close()
		return nil, errors.Join(err, removeSocketIfIdentity(path, identity))
	}
	info, err = os.Lstat(path)
	if err == nil {
		var current socketIdentity
		current, err = socketIdentityOf(info)
		if err == nil && (current != identity || info.Mode().Perm() != privateSocketMode) {
			err = errors.New("attach socket changed while securing it")
		}
	}
	if err != nil {
		_ = listener.Close()
		return nil, errors.Join(err, removeSocketIfIdentity(path, identity))
	}
	return &ownedUnixListener{UnixListener: listener, path: path, identity: identity}, nil
}

func (l *ownedUnixListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.UnixListener.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if err = checkPeerUID(conn); err != nil {
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}

func (l *ownedUnixListener) Close() error {
	l.once.Do(func() {
		err := l.UnixListener.Close()
		removeErr := removeSocketIfIdentity(l.path, l.identity)
		l.closeErr = errors.Join(err, removeErr)
	})
	return l.closeErr
}

func checkPeerUID(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var (
		cred   *unix.Ucred
		caller error
	)
	if err = raw.Control(func(fd uintptr) {
		cred, caller = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if caller != nil {
		return caller
	}
	if cred == nil {
		return errors.New("missing attach peer credentials")
	}
	return validatePeerUID(cred.Uid, uint32(os.Geteuid()))
}

func validatePeerUID(peer, current uint32) error {
	if peer != current {
		return fmt.Errorf("attach socket rejects uid %d", peer)
	}
	return nil
}

// FindPipes discovers live same-user sockets for the requested session id.
func FindPipes(id int) ([]string, error) {
	directory := localRuntimeDir()
	if err := validatePrivateDirectory(directory); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		match := socketName.FindStringSubmatch(entry.Name())
		if len(match) != 3 {
			continue
		}
		n, err := strconv.Atoi(match[2])
		if err != nil || n != id {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		identity, err := ownedSocketIdentity(path)
		if err != nil {
			continue
		}
		conn, dialErr := net.DialTimeout("unix", path, 150*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			paths = append(paths, path)
			continue
		}
		if errors.Is(dialErr, syscall.ECONNREFUSED) {
			_ = removeSocketIfIdentity(path, identity)
			continue
		}
		if !errors.Is(dialErr, syscall.ENOENT) {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return paths, nil
}
