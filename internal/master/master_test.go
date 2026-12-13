package master

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func socketPath(t *testing.T) string {
	t.Helper()
	// Short: a socket's path has little room.
	dir, err := os.MkdirTemp("/tmp", "master-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "m.sock")
}

func serve(t *testing.T, socket string, handle func(Request) Reply) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, socket, handle, nil) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if conn, err := net.Dial("unix", socket); err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing listens at the socket")
		}
	}
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve = %v", err)
		}
	}
}

func TestARequestIsAnsweredAndNobodyThereIsSaidSo(t *testing.T) {
	socket := socketPath(t)
	if _, err := Ask(context.Background(), socket, Request{Do: DoStatus}); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("with nobody there Ask = %v", err)
	}
	stop := serve(t, socket, func(r Request) Reply {
		return Reply{Result: Online, Detail: r.Do + " " + r.Name + " for " + r.From}
	})
	reply, err := Ask(context.Background(), socket, Request{Do: DoWake, Name: "web-1", From: "api-2"})
	if err != nil || reply.Result != Online || reply.Detail != "wake web-1 for api-2" {
		t.Fatalf("Ask = %+v, %v", reply, err)
	}
	stop()
	if _, err := Ask(context.Background(), socket, Request{Do: DoStatus}); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("after it ended Ask = %v", err)
	}
}

func TestAnAccountHasOneAgentMaster(t *testing.T) {
	socket := socketPath(t)
	stop := serve(t, socket, func(Request) Reply { return Reply{Result: Listed} })
	if err := Serve(context.Background(), socket, func(Request) Reply { return Reply{} }, nil); !errors.Is(err, ErrRunning) {
		t.Fatalf("a second one: Serve = %v", err)
	}
	// The first is still the one that answers.
	if reply, err := Ask(context.Background(), socket, Request{Do: DoStatus}); err != nil || reply.Result != Listed {
		t.Fatalf("Ask = %+v, %v", reply, err)
	}
	stop()
	// One that died left its socket behind; the next takes the name.
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stop = serve(t, socket, func(Request) Reply { return Reply{Result: Listed} })
	defer stop()
	if reply, err := Ask(context.Background(), socket, Request{Do: DoStatus}); err != nil || reply.Result != Listed {
		t.Fatalf("after a stale socket Ask = %+v, %v", reply, err)
	}
}
