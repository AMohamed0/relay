package document

import (
	"slices"
	"strconv"
	"strings"
)

// span is a piece of a line in one style.
type span struct {
	text         string
	bold, italic bool
	link         string
}

// inline writes the pieces of a line, joining those of one style.
func inline(spans []span) string {
	var b strings.Builder
	for i := 0; i < len(spans); {
		one := spans[i]
		var text strings.Builder
		for ; i < len(spans); i++ {
			next := spans[i]
			if next.bold != one.bold || next.italic != one.italic || next.link != one.link {
				break
			}
			text.WriteString(next.text)
		}
		said := text.String()
		core := strings.TrimSpace(said)
		if core == "" {
			b.WriteString(said)
			continue
		}
		lead, tail, _ := strings.Cut(said, core)
		b.WriteString(lead)
		mark := ""
		if one.bold {
			mark = "**"
		}
		if one.italic {
			mark += "*"
		}
		if one.link != "" {
			core = "[" + core + "](" + one.link + ")"
		}
		b.WriteString(mark + core + mark + tail)
	}
	return strings.TrimSpace(b.String())
}

// web is an address worth keeping, or nothing.
func web(address string) string {
	if strings.ContainsAny(address, " ()<>\n") {
		return ""
	}
	scheme, _, _ := strings.Cut(address, ":")
	switch strings.ToLower(scheme) {
	case "https", "http", "mailto":
		return address
	}
	return ""
}

// page collects the blocks of a document.
type page struct {
	b    strings.Builder
	list bool
}

func (p *page) add(block string, list bool) {
	if strings.TrimSpace(block) == "" {
		return
	}
	if p.b.Len() > 0 {
		p.b.WriteString("\n")
		if !list || !p.list {
			p.b.WriteString("\n")
		}
	}
	p.b.WriteString(block)
	p.list = list
}

func (p *page) heading(level int, text string) {
	if text != "" {
		p.add(strings.Repeat("#", min(max(level, 1), 6))+" "+strings.ReplaceAll(text, "\n", " "), false)
	}
}

// item adds a list item. number is 0 for a bullet.
func (p *page) item(level, number int, text string) {
	if text == "" {
		return
	}
	indent := strings.Repeat("    ", min(max(level, 0), 8))
	mark := "- "
	if number > 0 {
		mark = strconv.Itoa(number) + ". "
	}
	p.add(indent+mark+strings.ReplaceAll(text, "\n", "\n"+indent+"    "), true)
}

func (p *page) table(rows [][]string) {
	rows = slices.DeleteFunc(rows, func(row []string) bool { return strings.TrimSpace(strings.Join(row, "")) == "" })
	width := 0
	for _, row := range rows {
		width = max(width, len(row))
	}
	if width == 0 {
		return
	}
	var b strings.Builder
	for i, row := range rows {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("|")
		for _, cell := range row {
			b.WriteString(" " + cellText.Replace(strings.TrimSpace(cell)) + " |")
		}
		if i == 0 {
			b.WriteString(strings.Repeat("  |", width-len(row)))
			b.WriteString("\n|" + strings.Repeat(" --- |", width))
		}
	}
	p.add(b.String(), false)
}

var cellText = strings.NewReplacer("|", "\\|", "\r\n", "<br>", "\n", "<br>")

func picture(says string) string {
	if says = strings.Join(strings.Fields(says), " "); says != "" {
		return "[picture: " + says + "]"
	}
	return "[picture]"
}
