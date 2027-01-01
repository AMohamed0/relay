package document

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const spaces = ` xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`

const office2006 = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"

// made writes an office file of these parts, whose first link is to main.
func made(t *testing.T, name, main string, parts map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	parts["_rels/.rels"] = links("officeDocument", main)
	for name, said := range parts {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write([]byte(said))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(z.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return path
}

// links lists links of a part as pairs of kind and target, named r1, r2 and on.
func links(pairs ...string) string {
	var b strings.Builder
	b.WriteString("<Relationships>")
	for i := 0; i < len(pairs); i += 2 {
		mode := ""
		if pairs[i] == "hyperlink" {
			mode = ` TargetMode="External"`
		}
		b.WriteString(`<Relationship Id="r` + string(rune('1'+i/2)) + `" Type="` + office2006 + pairs[i] + `" Target="` + pairs[i+1] + `"` + mode + `/>`)
	}
	return b.String() + "</Relationships>"
}

func says(t *testing.T, path, want string) {
	t.Helper()
	if !Converts(path) {
		t.Errorf("%s is not converted", filepath.Base(path))
	}
	got, err := Markdown(t.Context(), path)
	if err != nil || got != want {
		t.Errorf("%s: %v\n%s\nwanted:\n%s", filepath.Base(path), err, got, want)
	}
}

func TestWord(t *testing.T) {
	item := func(list, level, text string) string {
		return `<w:p><w:pPr><w:numPr><w:ilvl w:val="` + level + `"/><w:numId w:val="` + list + `"/></w:numPr></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	cell := func(text string) string { return `<w:tc><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:tc>` }
	path := made(t, "brief.docx", "word/document.xml", map[string]string{
		"word/_rels/document.xml.rels": links("styles", "styles.xml", "numbering", "numbering.xml", "footnotes", "footnotes.xml", "hyperlink", "https://example.com/a", "hyperlink", "file:///etc/passwd"),
		"word/styles.xml": `<w:styles` + spaces + `><w:style w:styleId="Kop1"><w:name w:val="heading 1"/></w:style>
			<w:style w:styleId="Mine"><w:name w:val="Mine"/><w:basedOn w:val="Two"/></w:style><w:style w:styleId="Two"><w:name w:val="Two"/><w:pPr><w:outlineLvl w:val="1"/></w:pPr></w:style></w:styles>`,
		"word/numbering.xml": `<w:numbering` + spaces + `><w:abstractNum w:abstractNumId="7"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/></w:lvl><w:lvl w:ilvl="1"><w:numFmt w:val="bullet"/></w:lvl></w:abstractNum>
			<w:num w:numId="3"><w:abstractNumId w:val="7"/></w:num></w:numbering>`,
		"word/footnotes.xml": `<w:footnotes` + spaces + `><w:footnote w:id="2"><w:p><w:r><w:t>In euros.</w:t></w:r></w:p></w:footnote></w:footnotes>`,
		"word/document.xml": `<w:document` + spaces + `><w:body>
			<w:p><w:pPr><w:pStyle w:val="Kop1"/></w:pPr><w:r><w:rPr><w:b/></w:rPr><w:t>Launch plan</w:t></w:r></w:p>
			<w:p><w:r><w:t xml:space="preserve">Ship </w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">the </w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">box </w:t></w:r><w:r><w:rPr><w:b w:val="0"/></w:rPr><w:t>now</w:t></w:r>
				<w:del><w:r><w:t>never</w:t></w:r></w:del><w:ins><w:r><w:t>.</w:t></w:r></w:ins><w:r><w:rPr><w:vanish/></w:rPr><w:t>secret</w:t></w:r><w:r><w:footnoteReference w:id="2"/></w:r></w:p>
			<w:p><w:hyperlink r:id="r4"><w:r><w:t>Site</w:t></w:r></w:hyperlink><w:r><w:br/></w:r><w:hyperlink r:id="r5"><w:r><w:t>File</w:t></w:r></w:hyperlink></w:p>` +
			item("3", "0", "One") + item("3", "1", "Inner") + item("3", "0", "Two") +
			`<w:p><w:pPr><w:pStyle w:val="Mine"/></w:pPr><w:r><w:t>Costs</w:t></w:r></w:p>
			<w:tbl><w:tr>` + cell("Item") + cell("A|B") + `</w:tr><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>Box</w:t></w:r></w:p><w:p><w:r><w:t>big</w:t></w:r></w:p></w:tc></w:tr><w:tr>` + cell("") + cell("") + `</w:tr></w:tbl>
			</w:body></w:document>`,
	})
	says(t, path, `# Launch plan

Ship **the box** now.[^1]

[Site](https://example.com/a)
File

1. One
    - Inner
2. Two

## Costs

| Item | A\|B |
| --- | --- |
| Box<br>big |  |

[^1]: In euros.`)
}

func TestExcel(t *testing.T) {
	path := made(t, "costs.xlsx", "xl/workbook.xml", map[string]string{
		"xl/workbook.xml":            `<workbook` + spaces + `><sheets><sheet name="Costs" r:id="r1"/><sheet name="Old" state="hidden" r:id="r2"/><sheet name="Empty" r:id="r3"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": links("worksheet", "/xl/worksheets/a.xml", "worksheet", "worksheets/b.xml", "worksheet", "worksheets/c.xml", "sharedStrings", "sharedStrings.xml", "styles", "styles.xml"),
		"xl/sharedStrings.xml":       `<sst><si><t>Item</t></si><si><r><t>Bo</t></r><r><t>x</t></r><rPh><t>bokkusu</t></rPh></si></sst>`,
		"xl/styles.xml":              `<styleSheet><numFmts><numFmt numFmtId="170" formatCode="[$-409]d\ mmm"/><numFmt numFmtId="171" formatCode="[h]:mm"/><numFmt numFmtId="172" formatCode="0 &quot;days&quot;"/></numFmts><cellXfs><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="170"/><xf numFmtId="171"/><xf numFmtId="172"/></cellXfs></styleSheet>`,
		"xl/worksheets/a.xml": `<worksheet><sheetData><row><c r="B2" t="s"><v>0</v></c><c r="AD2" t="inlineStr"><is><t>When</t></is></c><c r="AE2" t="str"><v>Sum</v></c></row><row/>
			<row><c r="B4" t="s"><v>1</v></c><c r="AD4" s="1"><v>45292</v></c><c r="AE4"><v>0.30000000000000004</v></c></row>
			<row><c r="AD5" s="2"><v>45292.5</v></c><c r="AE5" t="b"><v>1</v></c></row>
			<row><c r="AD6" s="3"><v>1.5</v></c><c r="AE6" s="4"><v>12000000</v></c></row></sheetData></worksheet>`,
		"xl/worksheets/b.xml": `<worksheet><sheetData><row><c><v>1</v></c><c><v>2</v></c></row></sheetData></worksheet>`,
		"xl/worksheets/c.xml": `<worksheet><sheetData/></worksheet>`,
	})
	says(t, path, `## Costs

| Item | When | Sum |
| --- | --- | --- |
| Box | 2024-01-01 | 0.3 |
|  | 2024-01-01 12:00:00 | TRUE |
|  | 1.5 | 12000000 |

## Old (hidden)

| 1 | 2 |
| --- | --- |`)
}

func TestPowerPoint(t *testing.T) {
	shape := func(holds, body string) string {
		return `<p:sp><p:nvSpPr><p:nvPr>` + holds + `</p:nvPr></p:nvSpPr><p:txBody>` + body + `</p:txBody></p:sp>`
	}
	path := made(t, "talk.pptx", "ppt/presentation.xml", map[string]string{
		"ppt/presentation.xml":            `<p:presentation` + spaces + `><p:sldIdLst><p:sldId id="256" r:id="r2"/><p:sldId id="257" r:id="r1"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": links("slide", "slides/a.xml", "slide", "slides/b.xml"),
		"ppt/slides/_rels/b.xml.rels":     links("notesSlide", "../notes/n.xml"),
		"ppt/slides/b.xml": `<p:sld` + spaces + `><p:cSld><p:spTree>` +
			shape(`<p:ph type="title"/>`, `<a:p><a:r><a:rPr b="1"/><a:t>Plan</a:t></a:r></a:p>`) +
			shape(`<p:ph idx="1"/>`, `<a:p><a:r><a:t>One</a:t></a:r></a:p><a:p><a:pPr lvl="1"/><a:r><a:t>Inner</a:t></a:r></a:p>`) +
			shape(`<p:ph type="sldNum"/>`, `<a:p><a:fld><a:t>1</a:t></a:fld></a:p>`) +
			`<p:pic><p:nvPicPr><p:cNvPr descr="A box"/></p:nvPicPr></p:pic></p:spTree></p:cSld></p:sld>`,
		"ppt/slides/a.xml": `<p:sld` + spaces + ` show="0"><p:cSld><p:spTree><p:grpSp>` + shape("", `<a:p><a:r><a:rPr i="1"/><a:t>Loose</a:t></a:r></a:p>`) + `</p:grpSp>
			<p:graphicFrame><a:tbl><a:tr><a:tc><a:txBody><a:p><a:r><a:t>A</a:t></a:r></a:p></a:txBody></a:tc></a:tr></a:tbl></p:graphicFrame></p:spTree></p:cSld></p:sld>`,
		"ppt/notes/n.xml": `<p:notes` + spaces + `><p:cSld><p:spTree>` + shape(`<p:ph type="body"/>`, `<a:p><a:r><a:t>Say hello</a:t></a:r></a:p>`) + `</p:spTree></p:cSld></p:notes>`,
	})
	says(t, path, `## Slide 1: Plan

- One
    - Inner

[picture: A box]

Notes: Say hello

## Slide 2 (hidden)

*Loose*

| A |
| --- |`)
}

func TestOlderDocuments(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS converts these")
	}
	path := filepath.Join(t.TempDir(), "-note.rtf")
	rtf := `{\rtf1\ansi Hello {\b world}\par \trowd\cellx2000\cellx4000\pard\intbl A\cell\pard\intbl B\cell\row\pard After\par}`
	if err := os.WriteFile(path, []byte(rtf), 0o600); err != nil {
		t.Fatal(err)
	}
	says(t, path, "Hello **world**\n\n| A | B |\n| --- | --- |\n\nAfter")

	// A web page under another name is not read as one.
	page := filepath.Join(t.TempDir(), "page.doc")
	if err := os.WriteFile(page, []byte(`<img src="https://example.com/x.png"><b>Hi</b>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Markdown(t.Context(), page); err == nil && !strings.Contains(got, "<b>") {
		t.Errorf("a web page was read as one: %s", got)
	}
}

func TestWhatCannotBeConverted(t *testing.T) {
	body := func(in string) map[string]string {
		return map[string]string{"word/document.xml": `<w:document` + spaces + `><w:body>` + in + `</w:body></w:document>`}
	}
	scan := `<w:p><w:r><w:drawing><w:docPr descr="Page 1"/><a:pic/></w:drawing></w:r></w:p>`
	for name, one := range map[string]struct {
		parts map[string]string
		want  error
	}{
		"empty":     {body(""), errNoText},
		"scan":      {body(scan), errNoText},
		"deep":      {body(strings.Repeat("<w:x>", maxDepth) + strings.Repeat("</w:x>", maxDepth)), errTooLarge},
		"bomb":      {body(strings.Repeat(" ", maxParts)), errTooLarge},
		"cut short": {map[string]string{"word/document.xml": "<w:document><w:body>"}, nil},
		"no part":   {map[string]string{}, errNoPart},
	} {
		got, err := Markdown(t.Context(), made(t, "a.docx", "word/document.xml", one.parts))
		if err == nil || got != "" || one.want != nil && !errors.Is(err, one.want) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	plain := filepath.Join(t.TempDir(), "a.docx")
	if err := os.WriteFile(plain, []byte("PK\x03\x04"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Markdown(t.Context(), plain); err == nil {
		t.Error("a broken file was converted")
	}
	if Converts("notes.md") || Converts("app.zip") {
		t.Error("files of other kinds are converted")
	}
}
