//go:build windows

package ssh

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func setTestSDDL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("SecurityDescriptorFromString(%q): %v", sddl, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("sd.DACL(): %v", err)
	}
	err = windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	)
	if err != nil {
		t.Fatalf("SetNamedSecurityInfo(%q): %v", path, err)
	}
}

func TestLoadCredentialsWindowsPrivateFilePolicy(t *testing.T) {
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := tokenUser.User.Sid.String()
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"passwords":{"lab":"synthetic"}}`), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Current user only.
	setTestSDDL(t, path, fmt.Sprintf("D:P(A;;FA;;;%s)", sid))
	if creds, err := LoadCredentials(path); err != nil {
		t.Fatalf("current-user-only credentials rejected: %v", err)
	} else if pw, err := creds.Password("lab"); err != nil || pw != "synthetic" {
		t.Fatalf("loaded password mismatch: %q, %v", pw, err)
	}

	// 2. Current user + SYSTEM + Administrators.
	setTestSDDL(t, path, fmt.Sprintf("D:P(A;;FA;;;%s)(A;;FA;;;SY)(A;;FA;;;BA)", sid))
	if _, err := LoadCredentials(path); err != nil {
		t.Fatalf("current-user+SYSTEM+Admins credentials rejected: %v", err)
	}

	// 3. Reject BUILTIN\Users read access.
	setTestSDDL(t, path, fmt.Sprintf("D:P(A;;FA;;;%s)(A;;FR;;;BU)", sid))
	if _, err := LoadCredentials(path); err == nil {
		t.Fatal("BUILTIN\\Users-readable credentials were accepted")
	}

	// 4. Reject Everyone read access.
	setTestSDDL(t, path, fmt.Sprintf("D:P(A;;FA;;;%s)(A;;FR;;;WD)", sid))
	if _, err := LoadCredentials(path); err == nil {
		t.Fatal("Everyone-readable credentials were accepted")
	}

	// 5. Reject directory path.
	if err := CheckPrivateFile(dir); err == nil {
		t.Fatal("directory path was accepted as private file")
	}
}
