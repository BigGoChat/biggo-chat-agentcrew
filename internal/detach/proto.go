package detach

import (
	"encoding/binary"
	"errors"
	"io"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/pty"
)

// What goes over the socket between a terminal and the process that holds
// a session: a type, a length, and that many bytes.
const (
	// From the terminal.
	frameAttach  = 'a' // show the session here; the terminal's size
	frameInput   = 'd' // what was typed
	frameResize  = 'w' // the terminal's new size
	frameDetach  = 'q' // leave, the session stays
	frameInfo    = 'i' // describe the session
	frameStop    = 'k' // end the session
	frameLabel   = 'n' // from the launcher inside: the agent's codename
	frameOffline = 'f' // the bridge lost its connection
	frameOnline  = 'r' // from the session's bridge: it is connected to the chat

	// To the terminal.
	frameOutput   = 'o' // what the session wrote
	frameExit     = 'x' // the session ended; its exit code
	frameTaken    = 't' // another terminal attached
	frameDetached = 'b' // the answer to frameDetach
)

const maxFrame = 1 << 20

func frame(kind byte, payload []byte) []byte {
	out := make([]byte, 5, 5+len(payload))
	out[0] = kind
	binary.BigEndian.PutUint32(out[1:], uint32(len(payload)))
	return append(out, payload...)
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(head[1:])
	if size > maxFrame {
		return 0, nil, errors.New("detach: frame too large")
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return head[0], payload, nil
}

func sizeFrame(kind byte, size pty.Size) []byte {
	var payload [4]byte
	binary.BigEndian.PutUint16(payload[:], size.Rows)
	binary.BigEndian.PutUint16(payload[2:], size.Cols)
	return frame(kind, payload[:])
}

func frameSize(payload []byte) (pty.Size, bool) {
	if len(payload) != 4 {
		return pty.Size{}, false
	}
	size := pty.Size{Rows: binary.BigEndian.Uint16(payload), Cols: binary.BigEndian.Uint16(payload[2:])}
	return size, size.Rows > 0 && size.Cols > 0
}
