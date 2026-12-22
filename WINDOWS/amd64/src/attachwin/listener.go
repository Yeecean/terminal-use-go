//go:build windows

package attachwin

import (
	"fmt"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func PipePath(pid, id int) string {
	return fmt.Sprintf(`\\.\pipe\terminal-use-%d-%d`, pid, id)
}

// EndpointName and EndpointPlural describe the Windows attach endpoint for CLI
// messages.
func EndpointName() string   { return "pipe" }
func EndpointPlural() string { return "pipes" }

// ListenLocal admits only the process account; go-winio rejects remote pipe clients.
func ListenLocal(path string) (net.Listener, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("current account: %w", err)
	}
	descriptor := fmt.Sprintf("D:P(A;;GA;;;%s)", user.User.Sid.String())
	return winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: descriptor, InputBufferSize: 65536, OutputBufferSize: 65536})
}
