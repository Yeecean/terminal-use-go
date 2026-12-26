package ssh

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"unicode"
	"unicode/utf8"

	"terminal-use-go/internal/platform"
)

var (
	ErrUnsupportedPlatform       = errors.New("SSH credential permission checks are supported only on Linux in P1")
	ErrAutomaticPasswordDisabled = errors.New("automatic password authentication is disabled until its platform gate passes")
)

// Credentials contains password references loaded from a separate local file.
// It should be held only for the shortest useful connection operation.
type Credentials struct {
	Version   int
	Passwords map[string]string
}

type rawCredentials struct {
	Version   *int              `json:"version"`
	Passwords map[string]string `json:"passwords"`
}

// ParseCredentials strictly parses a version 1 credentials document.
func ParseCredentials(data []byte) (*Credentials, error) {
	if err := validateJSON(data); err != nil {
		return nil, fmt.Errorf("ssh credentials JSON: %w", err)
	}
	var raw rawCredentials
	if err := decodeStrict(data, &raw); err != nil {
		return nil, fmt.Errorf("ssh credentials: %w", err)
	}
	if raw.Version == nil || *raw.Version != configVersion {
		return nil, fmt.Errorf("ssh credentials version must be %d", configVersion)
	}
	if raw.Passwords == nil {
		return nil, errors.New("ssh credentials passwords is required")
	}
	credentials := &Credentials{Version: configVersion, Passwords: make(map[string]string, len(raw.Passwords))}
	for ref, password := range raw.Passwords {
		if err := validateAlias(ref, "password reference"); err != nil {
			return nil, err
		}
		if !utf8.ValidString(password) || len(password) < 1 || len([]byte(password)) > 4096 {
			return nil, fmt.Errorf("password %q must be 1..4096 UTF-8 bytes", ref)
		}
		for _, r := range password {
			if unicode.IsControl(r) {
				return nil, fmt.Errorf("password %q contains a control character", ref)
			}
		}
		credentials.Passwords[ref] = password
	}
	return credentials, nil
}

// LoadCredentials reads credentials only after platform ownership, permission
// (POSIX mode on Linux, NTFS ACL on Windows), regular-file, and symlink/reparse
// checks have passed. On Windows it reads from the same verified file handle.
func LoadCredentials(path string) (*Credentials, error) {
	if err := validateAbsolutePath(path, "ssh credentials path"); err != nil {
		return nil, err
	}
	if runtime.GOOS == "windows" && platform.SSHReadPrivateFile != nil {
		data, err := platform.SSHReadPrivateFile(path)
		if err != nil {
			return nil, err
		}
		return ParseCredentials(data)
	}
	if err := CheckPrivateFile(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ssh credentials: %w", err)
	}
	return ParseCredentials(data)
}

// CheckPrivateFile applies the platform private-file policy to a credentials
// file. Supported on Linux (POSIX owner/mode) and Windows (NTFS owner/DACL).
func CheckPrivateFile(path string) error {
	if runtime.GOOS == "windows" {
		if err := validateAbsolutePath(path, "private file path"); err != nil {
			return err
		}
		if platform.SSHCheckPrivateFile == nil {
			return ErrUnsupportedPlatform
		}
		return platform.SSHCheckPrivateFile(path)
	}
	if runtime.GOOS != "linux" {
		return ErrUnsupportedPlatform
	}
	if err := validateAbsolutePath(path, "private file path"); err != nil {
		return err
	}
	if err := checkTrustedParents(path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("private file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("private file must be a regular file")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("private file must not be a symlink")
	}
	if info.Mode().Perm()&0077 != 0 {
		return errors.New("private file permissions must be 0600 or stricter")
	}
	if err := requireCurrentOwner(info); err != nil {
		return err
	}

	// Re-stat an opened descriptor and compare identity. This closes the usual
	// path replacement race without importing Linux-only syscall definitions;
	// a replacement with a different inode/device is rejected.
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open private file: %w", err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat private file: %w", err)
	}
	if !opened.Mode().IsRegular() || opened.Mode()&0077 != 0 {
		return errors.New("private file changed during validation")
	}
	if !sameFileIdentity(info, opened) {
		return errors.New("private file changed during validation")
	}
	return requireCurrentOwner(opened)
}

func checkTrustedParents(path string) error {
	current := filepath.Dir(path)
	for {
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("private file parent: %w", err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("private file parent must be a real directory")
		}
		if err := requireTrustedOwner(info); err != nil {
			return err
		}
		// A root-owned sticky directory such as /tmp prevents another user
		// from renaming this user's existing file and is the normal secure
		// location for a private file created with an unpredictable name.
		if info.Mode().Perm()&0022 != 0 && info.Mode()&os.ModeSticky == 0 {
			return errors.New("private file parent is writable by group or others")
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		current = parent
	}
}

func requireCurrentOwner(info os.FileInfo) error {
	uid, err := currentUID()
	if err != nil {
		return err
	}
	owner, ok := fileUID(info)
	if !ok || owner != uid {
		return errors.New("private file must be owned by the current UID")
	}
	return nil
}

func requireTrustedOwner(info os.FileInfo) error {
	uid, err := currentUID()
	if err != nil {
		return err
	}
	owner, ok := fileUID(info)
	if !ok || (owner != uid && owner != 0) {
		return errors.New("private file parent has an untrusted owner")
	}
	return nil
}

func currentUID() (uint64, error) {
	identity, err := user.Current()
	if err != nil {
		return 0, fmt.Errorf("get current UID: %w", err)
	}
	uid, err := strconv.ParseUint(identity.Uid, 10, 64)
	if err != nil {
		return 0, errors.New("current UID is unavailable")
	}
	return uid, nil
}

func fileUID(info os.FileInfo) (uint64, bool) {
	value := reflect.ValueOf(info.Sys())
	if !value.IsValid() {
		return 0, false
	}
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return 0, false
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return 0, false
	}
	field := value.FieldByName("Uid")
	if !field.IsValid() {
		return 0, false
	}
	switch field.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return field.Uint(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if field.Int() >= 0 {
			return uint64(field.Int()), true
		}
	}
	return 0, false
}

func sameFileIdentity(a, b os.FileInfo) bool {
	if a.Name() != b.Name() || a.Size() != b.Size() || a.ModTime() != b.ModTime() {
		return false
	}
	av, bv := reflect.ValueOf(a.Sys()), reflect.ValueOf(b.Sys())
	return reflect.DeepEqual(av.Interface(), bv.Interface())
}

// PasswordGate is the explicit runtime authorization required before a
// password reference may be materialized for automatic authentication.
type PasswordGate func(Host) bool

// CredentialProvider keeps the access rule next to the password lookup. It
// does not provide an implicit or fallback automatic-login path.
type CredentialProvider struct{ credentials *Credentials }

func NewCredentialProvider(credentials *Credentials) (*CredentialProvider, error) {
	if credentials == nil {
		return nil, errors.New("credentials are required")
	}
	return &CredentialProvider{credentials: credentials}, nil
}

// PasswordFor returns a password only for a password host with automatic=true
// and a caller-supplied gate that explicitly allows this host.
func (p *CredentialProvider) PasswordFor(host Host, gate PasswordGate) (string, error) {
	if p == nil || p.credentials == nil {
		return "", errors.New("credentials are unavailable")
	}
	if host.Auth.Type != "password" {
		return "", errors.New("host authentication is not password")
	}
	if !host.Auth.Automatic || gate == nil || !gate(host) {
		return "", ErrAutomaticPasswordDisabled
	}
	password, ok := p.credentials.Passwords[host.Auth.PasswordRef]
	if !ok {
		return "", fmt.Errorf("password reference %q is not present", host.Auth.PasswordRef)
	}
	return password, nil
}

// Password returns a referenced password for non-automatic, human-mediated
// plumbing. Automatic callers must use PasswordFor and pass the gate.
func (c *Credentials) Password(ref string) (string, error) {
	if c == nil {
		return "", errors.New("credentials are unavailable")
	}
	if !refPattern.MatchString(ref) {
		return "", errors.New("invalid password reference")
	}
	password, ok := c.Passwords[ref]
	if !ok {
		return "", fmt.Errorf("password reference %q is not present", ref)
	}
	return password, nil
}
