package document

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxCells is how many cells are written, the empty ones between others too.
const maxCells = 2_000_000

type cell struct {
	column int
	text   string
}

func workbook(p *pack, name string, root *node) (string, error) {
	links, err := p.links(name)
	if err != nil {
		return "", err
	}
	strs, err := p.optional(kind(links, "sharedStrings"))
	if err != nil {
		return "", err
	}
	var shared []string
	for _, s := range strs.all("si") {
		shared = append(shared, runs(s))
	}
	styles, err := p.optional(kind(links, "styles"))
	if err != nil {
		return "", err
	}
	first := root.at("workbookPr").attr("date1904")
	day := days{dates: dateStyles(styles), old: first == "1" || first == "true"}
	var out page
	left := maxCells
	for _, s := range root.at("sheets").all("sheet") {
		target := links[s.ref("id")]
		if target.outside || target.target == "" {
			continue
		}
		sheet, err := p.part(target.target)
		if err != nil {
			return "", err
		}
		title := s.attr("name")
		if s.attr("state") != "" && s.attr("state") != "visible" {
			title += " (hidden)"
		}
		rows := readSheet(sheet, shared, day)
		table, cells := grid(rows, left)
		if left -= cells; left < 0 {
			return "", errTooLarge
		}
		if len(table) == 0 {
			continue
		}
		out.heading(2, title)
		out.table(table)
	}
	return out.b.String(), nil
}

func readSheet(sheet *node, shared []string, day days) [][]cell {
	var rows [][]cell
	for _, r := range sheet.at("sheetData").all("row") {
		var row []cell
		next := 0
		for _, c := range r.all("c") {
			at := next
			if ref := c.attr("r"); ref != "" {
				at = column(ref)
			}
			next = at + 1
			if text := value(c, shared, day); text != "" {
				row = append(row, cell{at, text})
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

// grid lines the cells up. Columns and rows with nothing in them are left out.
func grid(rows [][]cell, limit int) ([][]string, int) {
	places := map[int]int{}
	var used []int
	for _, row := range rows {
		for _, c := range row {
			if _, ok := places[c.column]; !ok {
				places[c.column] = 0
				used = append(used, c.column)
			}
		}
	}
	slices.Sort(used)
	for i, c := range used {
		places[c] = i
	}
	total := 0
	var out [][]string
	for _, row := range rows {
		last := 0
		for _, c := range row {
			last = max(last, places[c.column])
		}
		if total += last + 1; total > limit {
			return nil, total
		}
		line := make([]string, last+1)
		for _, c := range row {
			line[places[c.column]] = c.text
		}
		out = append(out, line)
	}
	return out, total
}

// column is the number of a cell's column, from its name such as AB12.
func column(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' || n > 1<<20 {
			break
		}
		n = n*26 + int(r-'A') + 1
	}
	return max(n-1, 0)
}

func value(c *node, shared []string, day days) string {
	said := c.at("v").said()
	switch c.attr("t") {
	case "s":
		if n, err := strconv.Atoi(said); err == nil && n >= 0 && n < len(shared) {
			return shared[n]
		}
		return ""
	case "inlineStr":
		return runs(c.at("is"))
	case "b":
		return map[string]string{"1": "TRUE", "0": "FALSE"}[said]
	case "str", "e", "d":
		return said
	}
	n, err := strconv.ParseFloat(said, 64)
	if err != nil {
		return said
	}
	if style, err := strconv.Atoi(c.attr("s")); err == nil && day.dates[style] {
		if text := day.text(n); text != "" {
			return text
		}
	}
	// Excel shows 15 digits, which hides what a sum is off by.
	if short, err := strconv.ParseFloat(strconv.FormatFloat(n, 'g', 15, 64), 64); err == nil {
		n = short
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

// runs is the text of a string, without how to pronounce it.
func runs(in *node) string {
	var b strings.Builder
	for _, n := range in.kids {
		switch n.name {
		case "t":
			b.WriteString(n.said())
		case "r":
			b.WriteString(n.at("t").said())
		}
	}
	return b.String()
}

// days tells dates from numbers: a workbook keeps both as numbers, and only
// the style of a cell says which it is.
type days struct {
	dates map[int]bool
	old   bool
}

func dateStyles(styles *node) map[int]bool {
	codes := map[int]bool{}
	for _, id := range []int{14, 15, 16, 17, 18, 19, 20, 21, 22, 45, 47} {
		codes[id] = true
	}
	for _, f := range styles.at("numFmts").all("numFmt") {
		if id, err := strconv.Atoi(f.attr("numFmtId")); err == nil {
			codes[id] = showsDate(f.attr("formatCode"))
		}
	}
	dates := map[int]bool{}
	for i, x := range styles.at("cellXfs").all("xf") {
		if id, err := strconv.Atoi(x.attr("numFmtId")); err == nil {
			dates[i] = codes[id]
		}
	}
	return dates
}

// showsDate reads a number format such as dd/mm/yyyy. Hours that run past a
// day, written [h], are an amount and no date.
func showsDate(code string) bool {
	code = strings.ToLower(code)
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '\\', '_', '*':
			i++
		case '"':
			end := strings.IndexByte(code[i+1:], '"')
			if end < 0 {
				return false
			}
			i += end + 1
		case '[':
			end := strings.IndexByte(code[i:], ']')
			if end < 0 || strings.Trim(code[i+1:i+end], "hms") == "" {
				return false
			}
			i += end
		case 'y', 'm', 'd', 'h', 's':
			return true
		}
	}
	return false
}

func (d days) text(n float64) string {
	if n < 0 || n >= 2_958_466 {
		return ""
	}
	first := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	if d.old {
		first = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	whole, part := math.Modf(n)
	at := first.AddDate(0, 0, int(whole)).Add(time.Duration(math.Round(part*86400)) * time.Second)
	switch {
	case whole == 0 && part > 0:
		return at.Format("15:04:05")
	case part == 0:
		return at.Format("2006-01-02")
	}
	return at.Format("2006-01-02 15:04:05")
}
