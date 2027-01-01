package commands

import (
	"strings"
	"unicode"
)

// addonLine is text that came from an addon, as one plain line for a terminal: a log line, what a
// sync said, a last error. An addon often copies such text from the system it talks to.
//
// Line breaks and tabs become spaces. Control characters (the C1 range included), and invisible
// format and separator characters such as the right-to-left override, are dropped. What is left
// can't move the cursor, rewrite the screen or write the clipboard (OSC 52). JSON and YAML output
// don't go through here: they carry the text as it came, for a program. What addon read prints is the
// addon's own, so there these characters are escaped (printableJSON, printableYAML).
func addonLine(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp):
			return -1
		}
		return r
	}, s)
}
