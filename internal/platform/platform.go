// Package platform is the shared boundary between the portable terminal
// engine and the OS-specific implementations under WINDOWS/ and linux/.
package platform

import (
	"context"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	"tuios.dev/shot"
)

// Terminal is the OS-specific half of a PTY-backed terminal.
type Terminal interface {
	ReadOutput([]byte) (int, error)
	WritePTY([]byte) (int, error)
	Resize(cols, rows int) error
	WaitProcess(cmd *exec.Cmd, recordError func(error)) error
	NormalReadError(err error) bool
	OutputDrainTimeout() time.Duration
	AfterProcessExit() error
	ClosePTY() error
	CloseOutput() error
	StopProcess(cmd *exec.Cmd, processDone <-chan struct{}, recordError func(error)) error
	PTYError() error
}

// Askpass is the OS-specific password broker used by managed SSH.
type Askpass interface {
	Env(executable string) map[string]string
	Close() error
}

// The selected implementations are installed by select_*.go. Each platform
// implementation package is independent of the shared packages so the
// dependency direction is always shared -> platform -> implementation.
var (
	NewTerminal                func(cmd *exec.Cmd, cols, rows int) (Terminal, error)
	TerminalDefaultShell       func() string
	TerminalCommandArgs        func(shell string, login bool, command *string) (args []string, attr *syscall.SysProcAttr, seedTERM bool, err error)
	TerminalFonts              func() []shot.Font
	AttachPipePath             func(pid, id int) string
	AttachFindPipes            func(id int) ([]string, error)
	AttachListenLocal          func(path string) (net.Listener, error)
	AttachDial                 func(ctx context.Context, path string) (net.Conn, error)
	AttachEnterClientConsole   func(inputTTY, outputTTY bool) (func() error, error)
	AttachResizeEvents         func() (<-chan os.Signal, func())
	AttachReadClientInput      func(ctx context.Context, file *os.File, buf []byte) (int, error)
	AttachWaitClientInput      func(done <-chan struct{})
	AttachIsExpectedDisconnect func(err error) bool
	SSHNewAskpass              func(password, target, purpose string, ttl time.Duration) (Askpass, error)
	SSHRunAskpassHelper        func() error
	SSHCheckPrivateFile        func(path string) error
	SSHReadPrivateFile         func(path string) ([]byte, error)
	MCPDefaultExecutableName   func() string
	MCPAttachShellName         func() string
	MCPAttachCommand           func(exe string, id int, path string) string
	CLIDefaultShellHelp        string
	CLIAttachEndpointName      string
	CLIAttachEndpointPlural    string
)
