// codexprobe is a development tool: it talks to the local Codex app-server
// daemon over its control socket and prints what comes back. Input lines:
//
//	send {"id":2,"method":"thread/loaded/list","params":{}}
//	sleep 3
package main

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

func main() {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".codex")
	}
	sock := filepath.Join(home, "app-server-control", "app-server-control.sock")
	if len(os.Args) > 1 {
		sock = os.Args[1]
	}
	width := 500
	if w, err := strconv.Atoi(os.Getenv("PROBE_WIDTH")); err == nil {
		width = w
	}
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}
	conn, _, err := dialer.Dial("ws://localhost/", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dial:", err)
		os.Exit(1)
	}
	start := time.Now()
	go func() {
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				fmt.Println("closed:", err)
				os.Exit(0)
			}
			text := string(data)
			if skip := os.Getenv("PROBE_SKIP"); skip != "" {
				drop := false
				for _, s := range strings.Split(skip, ",") {
					if strings.Contains(text, `"method":"`+s) {
						drop = true
					}
				}
				if drop {
					continue
				}
			}
			if len(text) > width {
				text = text[:width] + "…"
			}
			fmt.Printf("%5.1fs << %s\n", time.Since(start).Seconds(), text)
		}
	}()
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "sleep "):
			secs, _ := strconv.ParseFloat(strings.TrimPrefix(line, "sleep "), 64)
			time.Sleep(time.Duration(secs * float64(time.Second)))
		case strings.HasPrefix(line, "send "):
			fmt.Printf("%5.1fs >> %s\n", time.Since(start).Seconds(), strings.TrimPrefix(line, "send "))
			if err := conn.WriteMessage(websocket.TextMessage, []byte(strings.TrimPrefix(line, "send "))); err != nil {
				fmt.Println("write:", err)
			}
		}
	}
}
