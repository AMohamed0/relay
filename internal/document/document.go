// Package document turns office documents into Markdown, which every agent can
// read. Files are the person's, but may come from anyone, so all reading is
// bounded, and nothing in them is run or fetched.
package document

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// maxParts is how much of a document is read, unpacked.
	maxParts = 32 << 20
	// maxDepth is how deep its elements may be nested.
	maxDepth = 256
	// maxText is the longest Markdown that is made of one.
	maxText = 16 << 20
)

var (
	errTooLarge = errors.New("the document is too large to convert")
	errNoText   = errors.New("the document has no text")
)

// pictures finds what picture writes. A document of nothing else, such as a
// scan, would lose all there is in it.
var pictures = regexp.MustCompile(`\[picture[^\]]*\]`)

// Converts reports whether Markdown knows this kind of file, by its name.
func Converts(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".docx", ".docm", ".dotx", ".xlsx", ".xlsm", ".pptx", ".pptm", ".doc", ".rtf", ".odt":
		return true
	}
	return false
}

// Markdown is what a document says: its headings, text, lists and tables.
func Markdown(ctx context.Context, file string) (string, error) {
	var text string
	var err error
	switch ext := strings.ToLower(filepath.Ext(file)); ext {
	case ".doc", ".rtf", ".odt":
		text, err = older(ctx, file, strings.TrimPrefix(ext, "."))
	default:
		text, err = office(file)
	}
	switch {
	case err != nil:
		return "", err
	case len(text) > maxText:
		return "", errTooLarge
	case strings.TrimSpace(pictures.ReplaceAllString(text, "")) == "":
		return "", errNoText
	}
	return text, nil
}

func office(file string) (string, error) {
	r, err := zip.OpenReader(file)
	if err != nil {
		return "", err
	}
	defer r.Close()
	p := &pack{zip: &r.Reader, left: maxParts}
	links, err := p.links("")
	if err != nil {
		return "", err
	}
	for _, link := range links {
		if !strings.HasSuffix(link.kind, "/officeDocument") {
			continue
		}
		root, err := p.part(link.target)
		if err != nil {
			return "", err
		}
		switch root.name {
		case "document":
			return word(p, link.target, root)
		case "workbook":
			return workbook(p, link.target, root)
		case "presentation":
			return slides(p, link.target, root)
		}
	}
	return "", errors.New("this is not a document")
}

// pack is an office file: a zip of XML parts that link to each other.
type pack struct {
	zip  *zip.Reader
	left int64
}

// link leads from one part to another, or out to the web.
type link struct {
	kind, target string
	outside      bool
}

var errNoPart = errors.New("the document misses a part")

func (p *pack) part(name string) (*node, error) {
	for _, f := range p.zip.File {
		if f.Name != name {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		limited := &io.LimitedReader{R: r, N: p.left + 1}
		root, err := parse(xml.NewDecoder(limited))
		if p.left = limited.N - 1; p.left < 0 {
			return nil, errTooLarge
		}
		return root, err
	}
	return nil, errNoPart
}

// optional is a part that a document can do without.
func (p *pack) optional(name string) (*node, error) {
	root, err := p.part(name)
	if errors.Is(err, errNoPart) {
		return &node{}, nil
	}
	return root, err
}

// links are the links of a part by their id. The empty part is the whole file.
func (p *pack) links(part string) (map[string]link, error) {
	dir, base := path.Split(part)
	root, err := p.optional(dir + "_rels/" + base + ".rels")
	if err != nil {
		return nil, err
	}
	links := map[string]link{}
	for _, one := range root.all("Relationship") {
		l := link{kind: one.attr("Type"), target: one.attr("Target"), outside: one.attr("TargetMode") == "External"}
		if !l.outside {
			if strings.HasPrefix(l.target, "/") {
				l.target = l.target[1:]
			} else {
				l.target = path.Join(dir, l.target)
			}
		}
		links[one.attr("Id")] = l
	}
	return links, nil
}

// kind is the target of a part's only link of a kind, or nothing.
func kind(links map[string]link, suffix string) string {
	for _, l := range links {
		if !l.outside && strings.HasSuffix(l.kind, "/"+suffix) {
			return l.target
		}
	}
	return ""
}

// node is an element, or the text between elements when it has no name.
type node struct {
	name  string
	attrs []xml.Attr
	text  string
	kids  []*node
}

func parse(d *xml.Decoder) (*node, error) {
	top := &node{}
	open := []*node{top}
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		in := open[len(open)-1]
		switch t := token.(type) {
		case xml.StartElement:
			if len(open) > maxDepth {
				return nil, errTooLarge
			}
			n := &node{name: t.Name.Local, attrs: t.Attr}
			in.kids = append(in.kids, n)
			open = append(open, n)
		case xml.EndElement:
			open = open[:len(open)-1]
		case xml.CharData:
			if len(open) > 1 {
				in.kids = append(in.kids, &node{text: string(t)})
			}
		}
	}
	for _, n := range top.kids {
		if n.name != "" {
			return n, nil
		}
	}
	return nil, errNoText
}

func (n *node) attr(name string) string {
	for _, a := range n.attrs {
		if a.Name.Local == name && !strings.HasSuffix(a.Name.Space, "/relationships") {
			return a.Value
		}
	}
	return ""
}

// ref is the id of the link that an element uses.
func (n *node) ref(name string) string {
	for _, a := range n.attrs {
		if a.Name.Local == name && strings.HasSuffix(a.Name.Space, "/relationships") {
			return a.Value
		}
	}
	return ""
}

// at follows names down from an element. It answers an empty element when
// there is none, so that a missing one reads as one that says nothing.
func (n *node) at(names ...string) *node {
	for _, name := range names {
		next := &node{}
		for _, kid := range n.kids {
			if kid.name == name {
				next = kid
				break
			}
		}
		n = next
	}
	return n
}

func (n *node) has(name string) bool { return n.at(name).name != "" }

// on reports whether a switch such as bold is there and not turned off.
func (n *node) on(name string) bool {
	s := n.at(name)
	v := s.attr("val")
	return s.name != "" && v != "0" && v != "false" && v != "none" && v != "off"
}

// all are the elements of a name below this one, at any depth.
func (n *node) all(name string) []*node {
	var found []*node
	for _, kid := range n.kids {
		if kid.name == name {
			found = append(found, kid)
		} else {
			found = append(found, kid.all(name)...)
		}
	}
	return found
}

// said is the text directly in an element.
func (n *node) said() string {
	var b strings.Builder
	for _, kid := range n.kids {
		b.WriteString(kid.text)
	}
	return b.String()
}
