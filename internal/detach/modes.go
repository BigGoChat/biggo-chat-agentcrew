package detach

import (
	"slices"
	"strconv"
	"strings"
)

// modes follows what the program has switched on in its terminal (the
// alternate screen, mouse reporting, bracketed paste, a keyboard protocol),
// by reading what it writes. A terminal that attaches later knows none of
// it, and one that leaves would be left with all of it; restore and reset
// are the two sequences that settle that.
//
// It is not a terminal emulator: what is on the screen is not kept. The
// program is asked to draw again instead.
type modes struct {
	state     int
	param     []byte
	dec       map[int]bool // DEC private modes by number: set (h) or reset (l) last
	keyboard  []int        // flags pushed for the kitty keyboard protocol
	keypad    bool         // application keypad
	otherKeys int          // xterm's modifyOtherKeys level
}

const (
	stGround = iota
	stEscape
	stCSI
	stString
	stStringEscape
)

// The modes a terminal starts with switched on.
var onByDefault = map[int]bool{7: true, 25: true}

// The alternate screen, in the three numbers it goes by.
var alternateScreen = []int{47, 1047, 1049}

// Synchronized output holds the screen still until it is switched off; a
// terminal must never be handed it half-way.
const synchronizedOutput = 2026

func (m *modes) feed(data []byte) {
	for _, b := range data {
		switch m.state {
		case stGround:
			if b == 0x1b {
				m.state = stEscape
			}
		case stEscape:
			switch b {
			case '[':
				m.state, m.param = stCSI, m.param[:0]
			case ']', 'P', '_', '^', 'X':
				m.state = stString
			case '=':
				m.keypad, m.state = true, stGround
			case '>':
				m.keypad, m.state = false, stGround
			case 'c':
				// A full reset.
				*m = modes{}
			case 0x1b:
			default:
				m.state = stGround
			}
		case stCSI:
			switch {
			case b == 0x1b:
				m.state = stEscape
			case b >= 0x40 && b <= 0x7e:
				m.control(string(m.param), b)
				m.state = stGround
			case len(m.param) >= 64:
				m.state = stGround
			default:
				m.param = append(m.param, b)
			}
		case stString:
			switch b {
			case 0x07:
				m.state = stGround
			case 0x1b:
				m.state = stStringEscape
			}
		case stStringEscape:
			switch b {
			case '\\':
				m.state = stGround
			case 0x1b:
			default:
				m.state = stString
			}
		}
	}
}

func (m *modes) control(param string, final byte) {
	switch {
	case (final == 'h' || final == 'l') && strings.HasPrefix(param, "?"):
		if m.dec == nil {
			m.dec = map[int]bool{}
		}
		for _, field := range strings.Split(param[1:], ";") {
			if n, err := strconv.Atoi(field); err == nil {
				m.dec[n] = final == 'h'
			}
		}
	case final == 'u' && strings.HasPrefix(param, ">"):
		m.keyboard = append(m.keyboard, number(param[1:], 0))
	case final == 'u' && strings.HasPrefix(param, "<"):
		m.keyboard = m.keyboard[:max(0, len(m.keyboard)-number(param[1:], 1))]
	case final == 'u' && strings.HasPrefix(param, "="):
		flags, how, _ := strings.Cut(param[1:], ";")
		if len(m.keyboard) == 0 {
			m.keyboard = []int{0}
		}
		top := &m.keyboard[len(m.keyboard)-1]
		switch number(how, 1) {
		case 2:
			*top |= number(flags, 0)
		case 3:
			*top &^= number(flags, 0)
		default:
			*top = number(flags, 0)
		}
	case final == 'm' && (param == ">4" || strings.HasPrefix(param, ">4;")):
		_, level, _ := strings.Cut(param, ";")
		m.otherKeys = number(level, 0)
	}
}

func number(s string, fallback int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return fallback
}

func (m *modes) onAlternateScreen() bool {
	return slices.ContainsFunc(alternateScreen, func(n int) bool { return m.dec[n] })
}

// numbers are the DEC modes seen, the alternate screen first when first
// is set and last otherwise: a terminal enters it before anything is drawn
// and leaves it after everything else was put back.
func (m *modes) numbers(alternateFirst bool) []int {
	var screen, rest []int
	for n := range m.dec {
		if slices.Contains(alternateScreen, n) {
			screen = append(screen, n)
		} else {
			rest = append(rest, n)
		}
	}
	slices.Sort(screen)
	slices.Sort(rest)
	if alternateFirst {
		return append(screen, rest...)
	}
	return append(rest, screen...)
}

// restore is what puts a terminal that knows nothing in the state the
// program believes its terminal is in.
func (m *modes) restore() []byte {
	var out []byte
	for _, n := range m.numbers(true) {
		if n == synchronizedOutput || m.dec[n] == onByDefault[n] {
			continue
		}
		out = append(out, decMode(n, m.dec[n])...)
	}
	if m.keypad {
		out = append(out, "\x1b="...)
	}
	for _, flags := range m.keyboard {
		out = append(out, "\x1b[>"+strconv.Itoa(flags)+"u"...)
	}
	if m.otherKeys > 0 {
		out = append(out, "\x1b[>4;"+strconv.Itoa(m.otherKeys)+"m"...)
	}
	return out
}

// reset is what gives a terminal back to the shell it came from.
func (m *modes) reset() []byte {
	out := []byte("\x1b[0m")
	for _, n := range m.numbers(false) {
		if m.dec[n] != onByDefault[n] {
			out = append(out, decMode(n, onByDefault[n])...)
		}
	}
	if m.keypad {
		out = append(out, "\x1b>"...)
	}
	if len(m.keyboard) > 0 {
		out = append(out, "\x1b[<"+strconv.Itoa(len(m.keyboard))+"u"...)
	}
	if m.otherKeys > 0 {
		out = append(out, "\x1b[>4m"...)
	}
	return out
}

// leave is reset for a terminal that goes while the program is still
// drawing on it. A program that draws below the shell's lines, and not on
// a screen of its own, has the cursor in the middle of what it drew: the
// rest of it is cleared, for the shell to go on below.
func (m *modes) leave() []byte {
	out := m.reset()
	if !m.onAlternateScreen() {
		out = append(out, "\r\n\x1b[J"...)
	}
	return out
}

func decMode(n int, on bool) string {
	if on {
		return "\x1b[?" + strconv.Itoa(n) + "h"
	}
	return "\x1b[?" + strconv.Itoa(n) + "l"
}
