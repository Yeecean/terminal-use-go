package attach

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func TestPipeIsLocalAndAccountRestricted(t *testing.T) {
	path := fmt.Sprintf(`\\.\pipe\ownterminal-p2-acl-%d-%d`, os.Getpid(), time.Now().UnixNano())
	listener, err := ListenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan error, 1)
	go func() {
		conn, e := listener.Accept()
		if e == nil {
			e = conn.Close()
		}
		accepted <- e
	}()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	var handle windows.Handle
	deadline := time.Now().Add(2 * time.Second)
	for {
		handle, err = windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	defer windows.CloseHandle(handle)
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if acl.AceCount != 1 || !strings.Contains(sd.String(), user.User.Sid.String()) {
		t.Fatalf("unexpected pipe DACL: %s", sd.String())
	}
	if err = <-accepted; err != nil {
		t.Fatal(err)
	}
	deniedPath := path + "-other"
	otherSID := "S-1-5-19"
	if user.User.Sid.String() == otherSID {
		otherSID = "S-1-5-20"
	}
	denied, err := winio.ListenPipe(deniedPath, &winio.PipeConfig{SecurityDescriptor: fmt.Sprintf("D:P(A;;GA;;;%s)", otherSID)})
	if err != nil {
		t.Fatal(err)
	}
	defer denied.Close()
	go func() {
		conn, e := denied.Accept()
		if e == nil {
			_ = conn.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	other, err := winio.DialPipeContext(ctx, deniedPath)
	if err == nil {
		other.Close()
		t.Fatal("unexpectedly connected to a different account ACL")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "access is denied") && !strings.Contains(err.Error(), "拒绝访问") {
		t.Fatalf("expected access denied: %v", err)
	}
}
