// Package master is how the sessions of one account on one computer reach
// that account's AgentMaster, the process that brings ended sessions back:
// a socket in the state directory, one request and one reply for each
// connection.
package master

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"sync"
	"syscall"
	"time"
)

// What a request asks for.
const (
	DoWake   = "wake"
	DoStatus = "status"
)

// Request is what a session, or the person at a terminal, asks.
type Request struct {
	Do string `json:"do"`
	// Server is the chat server the agents are known on.
	Server  string `json:"server"`
	OwnerID string `json:"owner_id,omitempty"`
	// Name is the agent to bring back, by its whole codename.
	Name string `json:"name,omitempty"`
	// From is the agent that asks; empty when a person does.
	From string `json:"from,omitempty"`
}

// How a request ended.
const (
	Online      = "online"       // back, on the conversation it was on
	OnlineFresh = "online_fresh" // back, in a new conversation
	NotOnline   = "not_online"   // started, and waiting for something
	Running     = "running"      // was running already
	Unknown     = "unknown"      // no such agent was online from here
	Limited     = "limited"      // the one that asks has asked too often
	Full        = "full"         // as many sessions run as may
	Failed      = "failed"       // Detail says why
	Listed      = "listed"       // Agents holds the answer
)

// How an agent's session stands.
const (
	StateOnline  = "online"
	StateWaiting = "waiting" // running, not connected to the chat
	StateOwn     = "own"     // running on the terminal it was started in
	StateEnded   = "ended"
)

// Agent is an agent whose session was started on this computer.
type Agent struct {
	Codename string `json:"codename"`
	CLI      string `json:"cli"`
	Dir      string `json:"dir"`
	State    string `json:"state"`
}

// Reply is the AgentMaster's answer.
type Reply struct {
	Result string  `json:"result"`
	Detail string  `json:"detail,omitempty"`
	Agents []Agent `json:"agents,omitempty"`
	// Host, PID and Started say which AgentMaster answered.
	Host    string    `json:"host,omitempty"`
	PID     int       `json:"pid,omitempty"`
	Started time.Time `json:"started,omitempty"`
	// Service is set when the system's service manager started it.
	Service bool `json:"service,omitempty"`
	// Room is its codename in the owner's AgentMaster room, when it is in.
	Room string `json:"room,omitempty"`
}

// ErrNotRunning is returned by Ask when no AgentMaster listens.
var ErrNotRunning = errors.New("no AgentMaster is running")

// ErrRunning is returned by Serve when the account has one already.
var ErrRunning = errors.New("an AgentMaster is running already")

// askTimeout covers the longest answer: a session that is started twice,
// and each time given its time to come online.
const askTimeout = 3 * time.Minute

// Ask sends one request and waits for the answer.
func Ask(ctx context.Context, socket string, request Request) (Reply, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return Reply{}, ErrNotRunning
		}
		return Reply{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(askTimeout))
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return Reply{}, err
	}
	var reply Reply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		return Reply{}, err
	}
	return reply, nil
}

// Stopped checks the lifetime lock too. The listener closes before
// in-flight requests have finished, so a dial failure alone is ambiguous.
func Stopped(socket string) bool {
	f, err := os.OpenFile(socket+".lock", os.O_RDWR, 0)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// Serve answers requests at the socket until ctx ends. An account has one
// AgentMaster: the lock beside the socket is held for as long as this one
// runs, and a second one is told ErrRunning. ready, when given, runs once
// this one holds the lock and listens.
func Serve(ctx context.Context, socket string, handle func(Request) Reply, ready func()) error {
	lock, err := os.OpenFile(socket+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return ErrRunning
	}
	// Whatever is at the name was left by one that is gone.
	_ = os.Remove(socket)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer os.Remove(socket)
	if err := os.Chmod(socket, 0o600); err != nil {
		listener.Close()
		return err
	}
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	if ready != nil {
		// It is the account's one AgentMaster from here on.
		ready()
	}

	var serving sync.WaitGroup
	defer serving.Wait()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		serving.Add(1)
		go func() {
			defer serving.Done()
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var request Request
			if json.NewDecoder(conn).Decode(&request) != nil {
				return
			}
			reply := handle(request)
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_ = json.NewEncoder(conn).Encode(reply)
		}()
	}
}
