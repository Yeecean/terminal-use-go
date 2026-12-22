//go:build linux

package attachlinux

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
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

// EndpointName and EndpointPlural describe the Linux attach endpoint for CLI
// messages.
func EndpointName() string   { return "socket" }
func EndpointPlural() string { return "sockets" }

func localRuntimeDir() string {
	if root, ok := privateRuntimeBase(); ok {
		return filepath.Join(root, "terminal-use")
	}
	base := "/tmp"
	if info, err := os.Stat(base); err != nil || !info.IsDir() {
		if tmp := os.Getenv("TMPDIR"); filepath.IsAbs(tmp) {
			base = tmp
		} else if prefix := os.Getenv("PREFIX"); filepath.IsAbs(prefix) {
			base = filepath.Join(prefix, "tmp")
		}
	}
	return filepath.Join(base, fmt.Sprintf("terminal-use-%d", os.Geteuid()))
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
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil || validatePrivateDirectory(resolved) != nil {
		return "", false
	}
	return resolved, true
}

func ensurePrivateDirectory(path string) error {
	_, err := resolveOrCreatePrivateDirectory(path)
	return err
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

func splitRawPath(path string) (string, string, error) {
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return "", "", errors.New("attach socket path is empty or invalid")
	}
	index := strings.LastIndexByte(path, '/')
	var parent, name string
	switch index {
	case -1:
		parent, name = ".", path
	case 0:
		parent, name = "/", path[1:]
	default:
		parent, name = path[:index], path[index+1:]
	}
	if name == "" || name == "." || name == ".." {
		return "", "", errors.New("attach socket path must end in a name")
	}
	return parent, name, nil
}

func resolveExistingPrivateDirectory(path string) (string, error) {
	for len(path) > 1 && strings.HasSuffix(path, "/") {
		path = strings.TrimSuffix(path, "/")
	}
	if err := validatePrivateDirectory(path); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if err = validatePrivateDirectory(resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

func resolveOrCreatePrivateDirectory(path string) (string, error) {
	for len(path) > 1 && strings.HasSuffix(path, "/") {
		path = strings.TrimSuffix(path, "/")
	}
	if _, err := os.Lstat(path); err == nil {
		return resolveExistingPrivateDirectory(path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	parent, name, err := splitRawPath(path)
	if err != nil {
		return "", err
	}
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(resolvedParent, name)
	if err = os.Mkdir(candidate, privateDirectoryMode); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	return resolveExistingPrivateDirectory(candidate)
}

func resolveSocketPath(path string, createDirectory bool) (string, error) {
	directory, name, err := splitRawPath(path)
	if err != nil {
		return "", err
	}
	var resolvedDirectory string
	if createDirectory {
		resolvedDirectory, err = resolveOrCreatePrivateDirectory(directory)
	} else {
		resolvedDirectory, err = resolveExistingPrivateDirectory(directory)
	}
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedDirectory, name), nil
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

func validateLocalSocket(path string) (string, error) {
	resolvedPath, err := resolveSocketPath(path, false)
	if err != nil {
		return "", err
	}
	path = resolvedPath
	if _, err := ownedSocketIdentity(path); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode().Perm() != privateSocketMode {
		return "", fmt.Errorf("attach socket %s must have mode 0600", path)
	}
	return path, nil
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
	resolvedPath, err := resolveSocketPath(path, true)
	if err != nil {
		return nil, err
	}
	path = resolvedPath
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
	directory, err := resolveExistingPrivateDirectory(localRuntimeDir())
	if errors.Is(err, os.ErrNotExist) {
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
