package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/attach"
	product "terminal-use-go/internal/mcp"
	"terminal-use-go/internal/platform"
	"terminal-use-go/internal/session"
	sshpkg "terminal-use-go/internal/ssh"
	"terminal-use-go/internal/terminal"
)

// Main is the platform entrypoint body. The platform cmd packages call it.
func Main() {
	if sshpkg.IsAskpassHelperProcess() {
		if err := sshpkg.RunAskpassHelper(); err != nil {
			// Keep helper diagnostics generic: prompts and broker responses are
			// never written to stderr by this process.
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) > 1 && os.Args[1] == "attach" {
		return runAttach(os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "skills-dir" {
		if len(os.Args) != 2 {
			return errors.New("skills-dir takes no arguments")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		directory := filepath.Join(filepath.Dir(exe), "skills")
		info, err := os.Stat(filepath.Join(directory, "terminal-use", "SKILL.md"))
		if err != nil || info.IsDir() {
			return fmt.Errorf("bundled skill not found under %s", directory)
		}
		fmt.Println(directory)
		return nil
	}
	fs := flag.NewFlagSet("terminal-use", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cfg terminal.Config
	var help, version bool
	fs.StringVar(&cfg.Shell, "shell", "", "Shell to spawn (default "+platform.CLIDefaultShellHelp+")")
	fs.StringVar(&cfg.Cwd, "cwd", "", "Working directory")
	fs.IntVar(&cfg.Cols, "cols", 120, "Initial columns (1–1000)")
	fs.IntVar(&cfg.Rows, "rows", 30, "Initial rows (1–1000)")
	fs.IntVar(&cfg.Scrollback, "scrollback", 5000, "History lines (100–50000)")
	fs.BoolVar(&cfg.Login, "login", false, "Start a login shell")
	var keepAlive bool
	fs.BoolVar(&keepAlive, "keep-alive", true, "Keep interactive sessions alive despite idle time and capacity pressure (false restores LRU eviction and idle cleanup)")
	fs.BoolVar(&help, "help", false, "Show help")
	fs.BoolVar(&help, "h", false, "Show help")
	var transport, listen string
	var sshConfigPath string
	var sshOpenConfigPath string
	var sshCredentialsPath string
	var trustedHosts, trustedOrigins []string
	fs.StringVar(&transport, "transport", "stdio", "Transport: stdio or http")
	fs.StringVar(&listen, "listen", "127.0.0.1:8765", "HTTP listen address (loopback by default)")
	fs.StringVar(&sshConfigPath, "ssh-config", "", "Enable managed SSH tools using this absolute JSON configuration")
	fs.StringVar(&sshOpenConfigPath, "ssh-open-config", "", "Trusted absolute OpenSSH config for ssh_config_alias hosts")
	fs.StringVar(&sshCredentialsPath, "ssh-credentials", "", "Private credentials JSON for automatic SSH password hosts")
	fs.Func("http-trusted-host", "Additional accepted Host header (repeatable)", func(value string) error {
		trustedHosts = append(trustedHosts, value)
		return nil
	})
	fs.Func("http-trusted-origin", "Accepted browser Origin header (repeatable)", func(value string) error {
		trustedOrigins = append(trustedOrigins, value)
		return nil
	})
	fs.BoolVar(&version, "version", false, "Print version")
	fs.BoolVar(&version, "v", false, "Print version")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "terminal-use - MCP server for driving a real PTY/TTY\n\nUsage:\n  terminal-use [options]\n  terminal-use --transport http [--listen 127.0.0.1:8765]\n  terminal-use attach <sessionId> [--resize] [--socket PATH]\n  terminal-use skills-dir")
		fs.PrintDefaults()
	}
	if err := fs.Parse(os.Args[1:]); err != nil {
		return err
	}
	if len(fs.Args()) != 0 {
		return fmt.Errorf("unexpected argument: %s", fs.Args()[0])
	}
	if help {
		fs.Usage()
		return nil
	}
	if version {
		fmt.Println(product.Version)
		return nil
	}
	if cfg.Cols < 1 || cfg.Cols > 1000 || cfg.Rows < 1 || cfg.Rows > 1000 || cfg.Scrollback < 100 || cfg.Scrollback > 50000 {
		return errors.New("invalid dimensions or scrollback")
	}
	manager, err := session.New(session.Options{KeepAlive: keepAlive})
	if err != nil {
		return err
	}
	hub := attach.NewHub(manager)
	server, err := product.New(manager, cfg, hub)
	if err != nil {
		_ = manager.Close()
		return err
	}
	if err := product.ConfigureSSH(server, sshConfigPath, sshOpenConfigPath, sshCredentialsPath); err != nil {
		_ = manager.Close()
		hub.Close()
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	stopShutdown := context.AfterFunc(ctx, func() {
		_ = manager.Close()
		hub.Close()
	})
	defer stopShutdown()
	switch transport {
	case "stdio":
		err = server.MCP.Run(ctx, &sdk.StdioTransport{})
		if errors.Is(err, context.Canceled) {
			err = nil
		}
	case "http":
		err = ServeHTTP(ctx, server, listen, trustedHosts, trustedOrigins)
	default:
		err = fmt.Errorf("unknown transport %q", transport)
	}
	hub.Close()
	return errors.Join(err, manager.Close())
}

// ServeHTTP serves the authenticated Streamable HTTP transport.
func ServeHTTP(ctx context.Context, server *product.Server, listen string, trustedHosts, trustedOrigins []string) error {
	token := os.Getenv(product.HTTPTokenEnv)
	if strings.TrimSpace(token) == "" {
		return fmt.Errorf("%s must be set and non-blank for --transport http", product.HTTPTokenEnv)
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	handler, err := server.HTTPHandler(product.HTTPOptions{Addr: ln.Addr().String(), Token: token, TrustedHosts: trustedHosts, TrustedOrigins: trustedOrigins, Logger: logger})
	if err != nil {
		return errors.Join(err, ln.Close())
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 1 << 20}
	logger.Info("http mcp listening", "addr", ln.Addr().String(), "path", "/mcp", "trusted_hosts", len(trustedHosts), "trusted_origins", len(trustedOrigins))
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err = <-served:
	case <-ctx.Done():
		// Close rather than Shutdown: an open MCP event stream never drains on
		// its own, so waiting for connections would hang the stop.
		_ = srv.Close()
		err = <-served
	}
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

func runAttach(args []string) error {
	id := 0
	path := ""
	resize := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			fmt.Fprintln(os.Stderr, "Usage: terminal-use attach <sessionId> [--resize] [--socket PATH]\nPress Ctrl+] to detach.")
			return nil
		case arg == "--resize":
			resize = true
		case arg == "--socket":
			i++
			if i == len(args) {
				return errors.New("--socket requires a path")
			}
			path = args[i]
		case strings.HasPrefix(arg, "--socket="):
			path = strings.TrimPrefix(arg, "--socket=")
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown attach option %s", arg)
		default:
			if id != 0 {
				return errors.New("attach requires one sessionId")
			}
			n, err := strconv.Atoi(arg)
			if err != nil || n < 1 {
				return fmt.Errorf("invalid sessionId %q", arg)
			}
			id = n
		}
	}
	if id == 0 {
		return errors.New("attach requires a sessionId")
	}
	if path == "" {
		paths, err := attach.FindPipes(id)
		if err != nil {
			return err
		}
		if len(paths) == 0 {
			return fmt.Errorf("no running attach %s for session %d", platform.CLIAttachEndpointName, id)
		}
		if len(paths) > 1 {
			return fmt.Errorf("multiple attach %s for session %d; select one with --socket: %s", platform.CLIAttachEndpointPlural, id, strings.Join(paths, ", "))
		}
		path = paths[0]
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return attach.RunClient(ctx, path, id, resize)
}
