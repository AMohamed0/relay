package document

import (
	"strconv"
	"strings"
)

type wordFile struct {
	links   map[string]link
	styles  map[string]*node
	lists   map[string]map[string]*node
	notes   map[string]*node
	counts  map[string][]int
	noted   []string
	out     page
	waiting []*node
}

func word(p *pack, name string, root *node) (string, error) {
	links, err := p.links(name)
	if err != nil {
		return "", err
	}
	w := &wordFile{links: links, styles: map[string]*node{}, lists: map[string]map[string]*node{}, notes: map[string]*node{}, counts: map[string][]int{}}
	styles, err := p.optional(kind(links, "styles"))
	if err != nil {
		return "", err
	}
	for _, s := range styles.all("style") {
		w.styles[s.attr("styleId")] = s
	}
	numbering, err := p.optional(kind(links, "numbering"))
	if err != nil {
		return "", err
	}
	w.readLists(numbering)
	notes, err := p.optional(kind(links, "footnotes"))
	if err != nil {
		return "", err
	}
	for _, n := range notes.all("footnote") {
		w.notes[n.attr("id")] = n
	}
	w.blocks(root.at("body"))
	for i := 0; i < len(w.noted); i++ {
		w.out.add("[^"+strconv.Itoa(i+1)+"]: "+w.flat(w.notes[w.noted[i]]), false)
	}
	return w.out.b.String(), nil
}

func (w *wordFile) readLists(numbering *node) {
	kinds := map[string]map[string]*node{}
	for _, a := range numbering.all("abstractNum") {
		levels := map[string]*node{}
		for _, l := range a.all("lvl") {
			levels[l.attr("ilvl")] = l
		}
		kinds[a.attr("abstractNumId")] = levels
	}
	for _, n := range numbering.all("num") {
		w.lists[n.attr("numId")] = kinds[n.at("abstractNumId").attr("val")]
	}
}

func (w *wordFile) blocks(in *node) {
	for _, n := range in.kids {
		switch n.name {
		case "p":
			w.paragraph(n)
			w.boxes()
		case "tbl":
			w.table(n)
			w.boxes()
		case "del", "moveFrom", "Fallback":
		default:
			w.blocks(n)
		}
	}
}

// boxes writes the text boxes that hung on the block before.
func (w *wordFile) boxes() {
	waiting := w.waiting
	w.waiting = nil
	for _, box := range waiting {
		w.blocks(box)
	}
}

func (w *wordFile) paragraph(p *node) {
	look := p.at("pPr")
	style := look.at("pStyle").attr("val")
	spans := w.spans(p, span{}, nil)
	if level := w.heading(look, style); level > 0 {
		w.out.heading(level, inline(plain(spans)))
		return
	}
	text := inline(spans)
	if text == "" {
		return
	}
	list, level := w.list(look, style)
	if list == "" {
		w.out.add(text, false)
		return
	}
	w.out.item(level, w.number(list, level), text)
}

// chain is a style and those it is based on.
func (w *wordFile) chain(style string) []*node {
	var chain []*node
	for s := w.styles[style]; s != nil && len(chain) < 20; s = w.styles[s.at("basedOn").attr("val")] {
		chain = append(chain, s)
	}
	return chain
}

// heading is how deep a heading is, or 0. Word keeps the names of its own
// heading styles in English in every language.
func (w *wordFile) heading(look *node, style string) int {
	outline := func(look *node) int {
		if n, err := strconv.Atoi(look.at("outlineLvl").attr("val")); err == nil && n >= 0 && n < 9 {
			return n + 1
		}
		return 0
	}
	if look.has("outlineLvl") {
		return outline(look)
	}
	for _, s := range w.chain(style) {
		name := strings.ToLower(s.at("name").attr("val"))
		if name == "title" {
			return 1
		}
		if after, ok := strings.CutPrefix(name, "heading "); ok {
			if n, err := strconv.Atoi(after); err == nil {
				return n
			}
		}
		if s.at("pPr").has("outlineLvl") {
			return outline(s.at("pPr"))
		}
	}
	return 0
}

// list is the list a paragraph belongs to and its level there.
func (w *wordFile) list(look *node, style string) (string, int) {
	looks := []*node{look}
	for _, s := range w.chain(style) {
		looks = append(looks, s.at("pPr"))
	}
	list, level := "", ""
	for _, l := range looks {
		if n := l.at("numPr"); n.name != "" {
			if list == "" {
				list = n.at("numId").attr("val")
			}
			if level == "" {
				level = n.at("ilvl").attr("val")
			}
		}
	}
	if list == "0" || w.lists[list] == nil {
		return "", 0
	}
	n, _ := strconv.Atoi(level)
	return list, min(max(n, 0), 8)
}

// number counts on in a list. It is 0 for a bullet.
func (w *wordFile) number(list string, level int) int {
	l := w.lists[list][strconv.Itoa(level)]
	if l == nil {
		return 0
	}
	if f := l.at("numFmt").attr("val"); f == "bullet" || f == "none" {
		return 0
	}
	counts := w.counts[list]
	if counts == nil {
		counts = make([]int, 9)
		w.counts[list] = counts
	}
	if counts[level] == 0 {
		if start, err := strconv.Atoi(l.at("start").attr("val")); err == nil && start > 0 {
			counts[level] = start - 1
		}
	}
	counts[level]++
	clear(counts[level+1:])
	return counts[level]
}

// spans are the pieces of text in a paragraph. Deleted and hidden text is
// left out, as it is on paper.
func (w *wordFile) spans(in *node, style span, out []span) []span {
	for _, n := range in.kids {
		switch n.name {
		case "pPr", "rPr", "del", "moveFrom", "Fallback", "instrText", "":
		case "hyperlink":
			inner := style
			if l := w.links[n.ref("id")]; l.outside {
				inner.link = web(l.target)
			}
			out = w.spans(n, inner, out)
		case "r":
			look := n.at("rPr")
			if look.on("vanish") {
				continue
			}
			inner := style
			inner.bold, inner.italic = look.on("b"), look.on("i")
			out = w.spans(n, inner, out)
		case "t":
			style.text = n.said()
			out = append(out, style)
		case "tab":
			out = append(out, span{text: " "})
		case "noBreakHyphen":
			style.text = "-"
			out = append(out, style)
		case "br", "cr":
			if kind := n.attr("type"); kind == "" || kind == "textWrapping" {
				out = append(out, span{text: "\n"})
			}
		case "footnoteReference":
			if id := n.attr("id"); w.notes[id] != nil {
				w.noted = append(w.noted, id)
				out = append(out, span{text: "[^" + strconv.Itoa(len(w.noted)) + "]"})
			}
		case "drawing", "pict", "object":
			if boxes := n.all("txbxContent"); len(boxes) > 0 {
				w.waiting = append(w.waiting, boxes...)
			} else if len(n.all("pic"))+len(n.all("chart"))+len(n.all("imagedata")) > 0 {
				says := ""
				if about := n.all("docPr"); len(about) > 0 {
					says = about[0].attr("descr")
				}
				out = append(out, span{text: picture(says)})
			}
		default:
			out = w.spans(n, style, out)
		}
	}
	return out
}

// flat is everything in an element on one line each, for a cell or a note.
func (w *wordFile) flat(in *node) string {
	if in == nil {
		return ""
	}
	var lines []string
	for _, n := range in.kids {
		said := ""
		switch n.name {
		case "p":
			said = inline(w.spans(n, span{}, nil))
		case "tcPr", "del", "moveFrom", "Fallback", "":
		default:
			said = w.flat(n)
		}
		if said != "" {
			lines = append(lines, said)
		}
	}
	return strings.Join(lines, "\n")
}

func (w *wordFile) table(t *node) {
	var rows [][]string
	for _, r := range under(t, "tr", "tbl") {
		if r.at("trPr").has("del") {
			continue
		}
		var row []string
		for _, c := range under(r, "tc", "tbl") {
			row = append(row, w.flat(c))
			row = append(row, make([]string, wide(c.at("tcPr", "gridSpan").attr("val")))...)
		}
		rows = append(rows, row)
	}
	w.out.table(rows)
}

// under are the elements of a name that are not inside one named stop.
func under(in *node, name, stop string) []*node {
	var found []*node
	for _, n := range in.kids {
		switch n.name {
		case name:
			found = append(found, n)
		case stop, "Fallback":
		default:
			found = append(found, under(n, name, stop)...)
		}
	}
	return found
}

// wide is how many more columns a cell covers. Word has 63 at most.
func wide(span string) int {
	n, _ := strconv.Atoi(span)
	return min(max(n, 1), 63) - 1
}
