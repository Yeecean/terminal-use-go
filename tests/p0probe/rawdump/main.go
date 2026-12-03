// Temporary diagnostic: dump raw ConPTY bytes and the child's exit status.
package main

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	"github.com/charmbracelet/x/xpty"
)

func main() {
	pty, err := xpty.NewPty(80, 24)
	if err != nil {
		fmt.Println("newpty:", err)
		return
	}
	cmd := exec.Command("powershell.exe", "-NoLogo")
	if err := pty.Start(cmd); err != nil {
		fmt.Println("start:", err)
		return
	}
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := pty.Read(buf)
			fmt.Printf("read n=%d err=%v %q\n", n, err, string(buf[:n]))
			if err != nil {
				return
			}
		}
	}()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := xpty.WaitProcess(ctx, cmd)
		fmt.Printf("wait err=%v state=%v\n", err, cmd.ProcessState)
	}()
	time.Sleep(4 * time.Second)
	fmt.Println("writing command")
	pty.Write([]byte("echo hi\r"))
	time.Sleep(3 * time.Second)
	pty.Close()
	time.Sleep(1 * time.Second)
}
