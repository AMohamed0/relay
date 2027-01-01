package document

import (
	"strconv"
	"strings"
)

func slides(p *pack, name string, root *node) (string, error) {
	links, err := p.links(name)
	if err != nil {
		return "", err
	}
	var out page
	for i, one := range root.at("sldIdLst").all("sldId") {
		part := links[one.ref("id")].target
		slide, err := p.part(part)
		if err != nil {
			return "", err
		}
		more, err := p.links(part)
		if err != nil {
			return "", err
		}
		title := "Slide " + strconv.Itoa(i+1)
		if slide.attr("show") == "0" {
			title += " (hidden)"
		}
		var body page
		tree := slide.at("cSld", "spTree")
		if said := shapes(&body, tree, more); said != "" {
			title += ": " + said
		}
		out.heading(2, title)
		out.add(body.b.String(), false)
		notes, err := p.optional(kind(more, "notesSlide"))
		if err != nil {
			return "", err
		}
		for _, s := range notes.all("sp") {
			if s.at("nvSpPr", "nvPr", "ph").attr("type") != "body" {
				continue
			}
			var lines []string
			for _, para := range s.at("txBody").all("p") {
				if text := inline(said(para, nil)); text != "" {
					lines = append(lines, text)
				}
			}
			if len(lines) > 0 {
				out.add("Notes: "+strings.Join(lines, "\n"), false)
			}
		}
	}
	return out.b.String(), nil
}

// shapes writes what is on a slide, and answers its title.
func shapes(out *page, in *node, links map[string]link) (title string) {
	for _, n := range in.kids {
		switch n.name {
		case "sp":
			holds := n.at("nvSpPr", "nvPr", "ph")
			switch kind := holds.attr("type"); kind {
			case "sldNum", "dt", "ftr":
			case "title", "ctrTitle":
				var words []string
				for _, para := range n.at("txBody").all("p") {
					words = append(words, strings.Fields(inline(plain(said(para, links))))...)
				}
				title = strings.Join(words, " ")
			default:
				for _, para := range n.at("txBody").all("p") {
					text := inline(said(para, links))
					if holds.name == "" || kind == "subTitle" || para.at("pPr").has("buNone") {
						out.add(text, false)
						continue
					}
					level, _ := strconv.Atoi(para.at("pPr").attr("lvl"))
					out.item(level, 0, text)
				}
			}
		case "pic":
			out.add(picture(n.at("nvPicPr", "cNvPr").attr("descr")), false)
		case "graphicFrame":
			for _, t := range n.all("tbl") {
				var rows [][]string
				for _, r := range t.all("tr") {
					var row []string
					for _, c := range r.all("tc") {
						var lines []string
						for _, para := range c.all("p") {
							lines = append(lines, inline(said(para, links)))
						}
						row = append(row, strings.Join(lines, "\n"))
					}
					rows = append(rows, row)
				}
				out.table(rows)
			}
		case "Fallback":
		default:
			if inner := shapes(out, n, links); title == "" {
				title = inner
			}
		}
	}
	return title
}

func plain(spans []span) []span {
	for i := range spans {
		spans[i].bold, spans[i].italic = false, false
	}
	return spans
}

// said are the pieces of text in a paragraph of a slide.
func said(para *node, links map[string]link) []span {
	var out []span
	for _, n := range para.kids {
		switch n.name {
		case "r", "fld":
			look := n.at("rPr")
			one := span{text: n.at("t").said(), bold: look.attr("b") == "1", italic: look.attr("i") == "1"}
			if l := links[look.at("hlinkClick").ref("id")]; l.outside {
				one.link = web(l.target)
			}
			out = append(out, one)
		case "br":
			out = append(out, span{text: "\n"})
		}
	}
	return out
}
