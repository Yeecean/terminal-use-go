package ssh

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseCredentialsStrictAndBounded(t *testing.T) {
	credentials, err := ParseCredentials([]byte(`{"version":1,"passwords":{"lab-password":"synthetic-password"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := credentials.Password("lab-password"); err != nil || got != "synthetic-password" {
		t.Fatalf("password lookup = %q, %v", got, err)
	}
	cases := []string{
		`{"version":1,"passwords":{"lab":"a","lab":"b"}}`,
		`{"version":1,"passwords":{"-lab":"a"}}`,
		`{"version":1,"passwords":{"lab":"a\u0000b"}}`,
		`{"version":1,"passwords":{"lab":""}}`,
		`{"version":1,"passwords":{"lab":"a"},"extra":true}`,
	}
	for _, input := range cases {
		if _, err := ParseCredentials([]byte(input)); err == nil {
			t.Fatalf("expected credentials error for %s", input)
		}
	}
}

func TestCredentialProviderRequiresAutomaticPasswordGate(t *testing.T) {
	credentials, err := ParseCredentials([]byte(`{"version":1,"passwords":{"lab-password":"synthetic-password"}}`))
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewCredentialProvider(credentials)
	if err != nil {
		t.Fatal(err)
	}
	host := Host{Auth: Auth{Type: "password", PasswordRef: "lab-password", Automatic: true}}
	if _, err := provider.PasswordFor(host, nil); !errors.Is(err, ErrAutomaticPasswordDisabled) {
		t.Fatalf("nil gate error = %v", err)
	}
	if _, err := provider.PasswordFor(host, func(Host) bool { return false }); !errors.Is(err, ErrAutomaticPasswordDisabled) {
		t.Fatalf("rejected gate error = %v", err)
	}
	got, err := provider.PasswordFor(host, func(Host) bool { return true })
	if err != nil || got != "synthetic-password" {
		t.Fatalf("approved gate = %q, %v", got, err)
	}
	host.Auth.Automatic = false
	if _, err := provider.PasswordFor(host, func(Host) bool { return true }); !errors.Is(err, ErrAutomaticPasswordDisabled) {
		t.Fatalf("manual host error = %v", err)
	}
}

func TestLoadCredentialsLinuxPrivateFilePolicy(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux permission policy is intentionally platform-specific")
	}
	dir, err := os.MkdirTemp("", "terminal-use-ssh-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	privateDir := filepath.Join(dir, "private")
	if err := os.Mkdir(privateDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(privateDir, "credentials.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"passwords":{"lab":"synthetic"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCredentials(path); err != nil {
		t.Fatalf("secure credentials rejected: %v", err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCredentials(path); err == nil {
		t.Fatal("group-readable credentials were accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCredentials(link); err == nil {
		t.Fatal("symlink credentials were accepted")
	}
}

func TestLoadCredentialsRejectsRelativePathAndUnsupportedPlatform(t *testing.T) {
	if _, err := LoadCredentials("credentials.json"); err == nil {
		t.Fatal("relative credentials path was accepted")
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		if !errors.Is(CheckPrivateFile(filepath.Join(string(filepath.Separator), "credentials.json")), ErrUnsupportedPlatform) {
			t.Fatal("expected explicit platform error")
		}
	}
}
