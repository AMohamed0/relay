package document

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// older reads the kinds of document that macOS converts itself. It is told
// what the file is, so that one under a false name is not read as a web page,
// and not to load what the document links to.
func older(ctx context.Context, file, format string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/textutil", "-convert", "html", "-format", format, "-noload", "-stdout", "--", file)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(pipe, maxParts+1))
	if len(raw) > maxParts {
		cancel()
		err = errTooLarge
	}
	if err = errors.Join(err, cmd.Wait()); err != nil {
		return "", err
	}
	// Old files leave control characters behind, which no XML may hold.
	raw = bytes.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, raw)
	d := xml.NewDecoder(bytes.NewReader(raw))
	d.Strict, d.AutoClose, d.Entity = false, xml.HTMLAutoClose, xml.HTMLEntity
	root, err := parse(d)
	if err != nil {
		return "", err
	}
	var out page
	webBlocks(&out, root.at("body"), 0)
	return out.b.String(), nil
}

// webBlocks writes the blocks of a page that macOS made.
func webBlocks(out *page, in *node, level int) {
	number := 0
	for _, n := range in.kids {
		switch n.name {
		case "":
		case "p":
			spans := webSpans(n, span{}, nil)
			if depth, count, rest, ok := typedItem(spans); ok {
				out.item(depth, count, inline(rest))
				continue
			}
			out.add(inline(spans), false)
		case "h1", "h2", "h3", "h4", "h5", "h6":
			out.heading(int(n.name[1]-'0'), inline(plain(webSpans(n, span{}, nil))))
		case "ul", "ol":
			next := level
			if in.name == "ul" || in.name == "ol" {
				next++
			}
			webBlocks(out, n, next)
		case "li":
			number++
			text := inline(webSpans(n, span{}, nil))
			// RTF types the mark out as well.
			if mark, rest, ok := strings.Cut(text, "\t"); ok {
				if n, err := strconv.Atoi(strings.TrimRight(mark, ".)")); err == nil && n > 0 {
					number, text = n, rest
				} else if strings.IndexFunc(mark, unicode.IsLetter) < 0 {
					text = rest
				}
			}
			count := 0
			if in.name == "ol" {
				count = number
			}
			out.item(level, count, text)
		case "table":
			var rows [][]string
			for _, r := range under(n, "tr", "table") {
				var row []string
				for _, c := range under(r, "td", "table") {
					row = append(row, webFlat(c))
					row = append(row, make([]string, wide(c.attr("colspan")))...)
				}
				rows = append(rows, row)
			}
			out.table(rows)
		default:
			webBlocks(out, n, level)
		}
	}
}

// typedItem tells a list item that is only typed out as one: a tab, its mark,
// and another tab. Old Word files come that way.
func typedItem(spans []span) (level, number int, rest []span, ok bool) {
	if len(spans) < 4 || strings.TrimSpace(spans[0].text) != "" || !strings.Contains(spans[0].text, "\t") || !strings.Contains(spans[2].text, "\t") {
		return 0, 0, nil, false
	}
	mark := strings.TrimSpace(spans[1].text)
	switch mark {
	case "•", "-", "–":
		return 0, 0, spans[3:], true
	case "◦", "o":
		return 1, 0, spans[3:], true
	case "▪", "\uf0a7":
		return 2, 0, spans[3:], true
	case "\uf0b7":
		return 0, 0, spans[3:], true
	}
	if n, err := strconv.Atoi(strings.TrimRight(mark, ".)")); err == nil && n > 0 {
		return 0, n, spans[3:], true
	}
	return 0, 0, nil, false
}

func webSpans(in *node, style span, out []span) []span {
	for _, n := range in.kids {
		inner := style
		switch n.name {
		case "":
			inner.text = n.text
			out = append(out, inner)
			continue
		case "br":
			out = append(out, span{text: "\n"})
			continue
		case "img":
			out = append(out, span{text: picture(n.attr("alt"))})
			continue
		case "b", "strong":
			inner.bold = true
		case "i", "em":
			inner.italic = true
		case "a":
			inner.link = web(n.attr("href"))
		}
		out = webSpans(n, inner, out)
	}
	return out
}

func webFlat(in *node) string {
	var lines []string
	for _, n := range in.kids {
		said := ""
		switch n.name {
		case "":
		case "p", "li":
			said = inline(webSpans(n, span{}, nil))
		default:
			said = webFlat(n)
		}
		if said != "" {
			lines = append(lines, said)
		}
	}
	return strings.Join(lines, "\n")
}
