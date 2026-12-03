// P0 spike: the official MCP Go SDK over (a) in-memory transport and (b) a real
// child process speaking stdio through CommandTransport. The child is this same
// binary in "serve" mode, so the test covers the transport the product will use.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var failed bool

func check(name string, ok bool, detail string) {
	status := "PASS"
	if !ok {
		status = "FAIL"
		failed = true
	}
	fmt.Printf("%s  %-22s %s\n", status, name, detail)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		serve()
		return
	}
	ctx := context.Background()
	smokeInMemory(ctx)
	smokeStdio(ctx)
	if failed {
		os.Exit(1)
	}
}

// serve is the child side: a stdio server that lives until stdin closes.
func serve() {
	server := newServer()
	if _, err := server.Connect(context.Background(), &mcp.StdioTransport{}, nil); err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		os.Exit(1)
	}
}

func newServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "p0-smoke", Version: "0.0.1"}, nil)
	server.AddTool(&mcp.Tool{
		Name:        "echo_text",
		Description: "Echoes text and returns the PNG the probe just rendered",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"text": map[string]any{"type": "string"}},
			"required":   []string{"text"},
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Text string `json:"text"`
		}
		raw, _ := json.Marshal(req.Params.Arguments)
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
		path := "p0-screenshot.png"
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("probe screenshot missing (%s): %w", path, err)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "echo:" + args.Text},
			&mcp.ImageContent{Data: data, MIMEType: "image/png"},
		}}, nil
	})
	return server
}

func newClient() *mcp.Client {
	return mcp.NewClient(&mcp.Implementation{Name: "p0-client", Version: "0.0.1"}, nil)
}

func smokeInMemory(ctx context.Context) {
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := newServer()
	if _, err := server.Connect(ctx, serverTransport, nil); err != nil {
		check("memory-connect", false, err.Error())
		return
	}
	session, err := newClient().Connect(ctx, clientTransport, nil)
	if err != nil {
		check("memory-connect", false, err.Error())
		return
	}
	defer session.Close()
	check("memory-connect", true, "in-memory transport")
	checkToolSurface(ctx, session, "memory")
}

func smokeStdio(ctx context.Context) {
	exe, err := os.Executable()
	if err != nil {
		check("stdio-connect", false, err.Error())
		return
	}
	cmd := exec.Command(exe, "serve")
	cmd.Stderr = os.Stderr
	transport := &mcp.CommandTransport{Command: cmd}
	session, err := newClient().Connect(ctx, transport, nil)
	if err != nil {
		check("stdio-connect", false, err.Error())
		return
	}
	check("stdio-connect", true, "spawned "+filepath.Base(exe)+" serve")

	checkToolSurface(ctx, session, "stdio")

	closeErr := session.Close()
	code := -1
	state := "unknown"
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
		state = cmd.ProcessState.String()
	}
	check("stdio-child-exit", closeErr == nil && code == 0,
		fmt.Sprintf("close=%v code=%d state=%s", closeErr, code, state))
}

// checkToolSurface asserts list, text call, image call and error handling for
// one connection and prefixes each result with the transport name.
func checkToolSurface(ctx context.Context, session *mcp.ClientSession, prefix string) {
	tools, err := session.ListTools(ctx, nil)
	ok := err == nil && tools != nil && len(tools.Tools) == 1 && tools.Tools[0].Name == "echo_text"
	count := 0
	if tools != nil {
		count = len(tools.Tools)
	}
	check(prefix+"-tools-list", ok, fmt.Sprintf("err=%v count=%d", err, count))

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "echo_text", Arguments: map[string]any{"text": "hi"}})
	if err != nil || result == nil || result.IsError {
		check(prefix+"-call-text", false, fmt.Sprintf("tool error: %v result=%v", err, result))
		check(prefix+"-call-image", false, "skipped")
		return
	}
	var text string
	var image *mcp.ImageContent
	for _, c := range result.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			text = v.Text
		case *mcp.ImageContent:
			image = v
		}
	}
	check(prefix+"-call-text", text == "echo:hi", fmt.Sprintf("text=%q", text))

	okImage := false
	detail := "no image content"
	if image != nil {
		if img, derr := png.Decode(bytes.NewReader(image.Data)); derr == nil {
			okImage = image.MIMEType == "image/png" && img.Bounds().Dx() > 0 && img.Bounds().Dy() > 0
			detail = fmt.Sprintf("mime=%s %dx%d %d bytes", image.MIMEType, img.Bounds().Dx(), img.Bounds().Dy(), len(image.Data))
		} else {
			detail = "undecodable: " + derr.Error()
		}
	}
	check(prefix+"-call-image", okImage, detail)

	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "no_such_tool"})
	check(prefix+"-unknown-tool", err != nil, fmt.Sprintf("err=%v", err))
}
