package screen

import (
	"fmt"
	"strings"
)

// ANSI writes a frame the way a program would print it, for a recording that
// a test can show again.
func (f Frame) ANSI() string {
	var b strings.Builder
	for i, row := range f.Rows {
		if i > 0 {
			b.WriteString("\r\n")
		}
		var pen style
		end := len(row.cells)
		for end > 0 && row.cells[end-1] == blank {
			end--
		}
		for _, c := range row.cells[:end] {
			if c.style != pen {
				pen = c.style
				b.WriteString("\x1b[0")
				for _, on := range []struct {
					set  bool
					code int
				}{{pen.Bold, 1}, {pen.Dim, 2}, {pen.Reverse, 7}, {pen.Struck, 9}, {pen.Ink != Plain, 30 + int(pen.Ink)}, {pen.Filled, 40 + int(pen.Bed)}} {
					if on.set {
						fmt.Fprintf(&b, ";%d", on.code)
					}
				}
				b.WriteString("m")
			}
			b.WriteString(c.text)
		}
		if pen != (style{}) {
			b.WriteString("\x1b[0m")
		}
	}
	fmt.Fprintf(&b, "\x1b[%d;%dH", f.Y+1, f.X+1)
	if !f.Shown {
		b.WriteString("\x1b[?25l")
	}
	return b.String()
}
