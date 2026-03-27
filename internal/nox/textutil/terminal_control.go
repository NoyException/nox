package textutil

import (
	"strings"
	"unicode/utf8"
)

type TerminalControlStripStats struct {
	RemovedBytes     int  `json:"removed_bytes,omitempty"`
	RemovedSequences int  `json:"removed_sequences,omitempty"`
	HadInvalidUTF8   bool `json:"had_invalid_utf8,omitempty"`
}

func (s TerminalControlStripStats) Changed() bool {
	return s.RemovedBytes > 0 || s.RemovedSequences > 0 || s.HadInvalidUTF8
}

// StripTerminalControl removes ANSI escape sequences and other terminal
// control bytes that can corrupt TUI rendering or the host terminal state.
func StripTerminalControl(text string) (string, TerminalControlStripStats) {
	if text == "" {
		return "", TerminalControlStripStats{}
	}

	stats := TerminalControlStripStats{}
	if valid := strings.ToValidUTF8(text, "\uFFFD"); valid != text {
		text = valid
		stats.HadInvalidUTF8 = true
	}

	var b strings.Builder
	b.Grow(len(text))

	for i := 0; i < len(text); {
		switch text[i] {
		case 0x1b:
			n := consumeTerminalEscape(text[i:])
			if n <= 0 {
				n = 1
			}
			stats.RemovedBytes += n
			stats.RemovedSequences++
			i += n
		case 0x9b:
			n := 1 + consumeCSIBytes(text[i+1:])
			stats.RemovedBytes += n
			stats.RemovedSequences++
			i += n
		case '\r':
			if i+1 < len(text) && text[i+1] == '\n' {
				i++
				continue
			}
			b.WriteByte('\n')
			i++
		default:
			if text[i] < utf8.RuneSelf {
				c := text[i]
				if c < 0x20 {
					if c == '\n' || c == '\t' {
						b.WriteByte(c)
					} else {
						stats.RemovedBytes++
					}
					i++
					continue
				}
				b.WriteByte(c)
				i++
				continue
			}
			r, size := utf8.DecodeRuneInString(text[i:])
			if r == utf8.RuneError && size == 1 {
				stats.HadInvalidUTF8 = true
			}
			b.WriteString(text[i : i+size])
			i += size
		}
	}

	return b.String(), stats
}

func consumeTerminalEscape(text string) int {
	if len(text) == 0 || text[0] != 0x1b {
		return 0
	}
	if len(text) == 1 {
		return 1
	}
	switch text[1] {
	case '[':
		return 2 + consumeCSIBytes(text[2:])
	case ']':
		return consumeOSCBytes(text)
	case 'P', 'X', '^', '_':
		return consumeStringTerminatedEscape(text)
	case '(', ')', '*', '+', '-', '.', '/', '#', '%':
		if len(text) >= 3 {
			return 3
		}
		return len(text)
	default:
		return 2
	}
}

func consumeCSIBytes(text string) int {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x40 && text[i] <= 0x7e {
			return i + 1
		}
	}
	return len(text)
}

func consumeOSCBytes(text string) int {
	for i := 2; i < len(text); i++ {
		switch text[i] {
		case 0x07:
			return i + 1
		case 0x1b:
			if i+1 < len(text) && text[i+1] == '\\' {
				return i + 2
			}
		}
	}
	return len(text)
}

func consumeStringTerminatedEscape(text string) int {
	for i := 2; i < len(text); i++ {
		if text[i] == 0x1b && i+1 < len(text) && text[i+1] == '\\' {
			return i + 2
		}
	}
	return len(text)
}
