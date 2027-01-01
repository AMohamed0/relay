package screen

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	chosen  = regexp.MustCompile(`\s*\(selected\)`)
	beyond  = regexp.MustCompile(`(?i)^\d+ more (above|below)$`)
	settled = regexp.MustCompile(`^(.+?), (on|off)((?:, unavailable)?)(?:[.,] (.*))?$`)
	opens   = regexp.MustCompile(`, opens$`)
	// stated is what a line says of the thing it names, before the name.
	stated   = regexp.MustCompile(`^([a-z][a-z' ]{1,30}): (\S.*)$`)
	lettered = regexp.MustCompile(`^([a-z])\. (\S.*)$`)
	byLetter = regexp.MustCompile(`(?i)^enter ([a-z](?:/[a-z])+)\b:?`)
	sought   = regexp.MustCompile(`(?i)^search: (.+)$`)
	several  = regexp.MustCompile(`(?i)\bfor several\b`)
	field    = regexp.MustCompile(`^>(?: (.*))?$`)
	warned   = regexp.MustCompile(`(?i)^(?:warning|error): `)
)

// ReadSpoken makes a page of a screen that is written for a screen reader:
// one thing on each line, nothing beside it, no marks and no colours. What is
// chosen is said in words, and the cursor stands on the line it is about,
// whether or not it can be seen.
func ReadSpoken(rows []Row, x, y int) Page {
	lines := make([]line, len(rows))
	for i, row := range rows {
		lines[i] = prepare(row)
	}
	if y >= len(lines) {
		y = -1
	}
	var p Page
	for i := range lines {
		if byLetter.MatchString(lines[i].text) {
			p.letters(lines[:i])
			p.Numbers, lines[i].used, lines[i].text = true, true, ""
			break
		}
	}
	p.hints(lines)
	moves := slices.ContainsFunc(p.Keys, func(k Key) bool { return strings.Contains(k.Name, "↓") })
	first := slices.IndexFunc(lines, func(l line) bool { return l.text != "" && !l.used })
	if first < 0 {
		p.name()
		return p
	}
	if !p.header(lines, first) && first != y {
		p.Title, lines[first].used = title(lines[first].text), true
	}
	for i := range lines {
		if text := lines[i].text; byNumber.MatchString(text) && several.MatchString(text) {
			// Which numbers, and how many, is the person's to write.
			p.Input, lines[i].used = &Input{Label: text}, true
			break
		} else if byNumber.MatchString(text) {
			// What is typed so far stands at the end of this line.
			p.Numbers, lines[i].used = true, true
		} else if m := beyond.FindStringSubmatch(text); m != nil {
			p.Above, p.Below, lines[i].used = p.Above || m[1] == "above", p.Below || m[1] == "below", true
		} else if narrow.MatchString(text) && !lines[i].used {
			// The field takes letters only while the cursor is in it.
			if lines[i].used = true; i == y {
				p.Search = text
			}
		} else if m := sought.FindStringSubmatch(text); m != nil && i == y {
			p.Search, p.Query, lines[i].used = "Search", m[1], true
		}
	}
	from, to := -1, -1
	if p.Input == nil {
		from, to = p.numbered(lines)
	}
	if from >= 0 && !p.Numbers && y >= 0 {
		if m := numbered.FindStringSubmatch(lines[y].text); m != nil {
			for i := range p.Options {
				p.Options[i].At = strconv.Itoa(p.Options[i].Number) == m[1]
			}
		}
	}
	if len(p.Options) == 0 && p.Input == nil {
		p.fields(lines)
	}
	if len(p.Options) == 0 && p.Input == nil && moves && y >= 0 {
		if p.Search == "" {
			from, to = p.around(lines, y, y)
		} else if begin := slices.IndexFunc(lines[y:], func(l line) bool { return !l.used && stated.MatchString(l.text) }); begin > 0 {
			// The keys are in the field above the list.
			from, to = p.around(lines, y+begin, -1)
		}
	}
	settings := slices.ContainsFunc(p.Options, func(c Choice) bool { return c.Check != "" || opens.MatchString(c.Label) })
	for i := range p.Options {
		one := &p.Options[i]
		one.Label = opens.ReplaceAllString(one.Label, "")
		if label, value, more := strings.Cut(one.Label, ", "); settings && more && one.Check == "" {
			one.Label, one.Note = label, strings.TrimSpace(value+" "+one.Note)
		}
	}
	p.words(lines, from, to, x, y, false)
	p.arrows()
	p.name()
	return p
}

// header reads the line that names a page and its tabs, and the line after
// it that says which tab is open.
func (p *Page) header(lines []line, at int) bool {
	names := gap.Split(lines[at].text, -1)
	on := slices.IndexFunc(names, chosen.MatchString)
	if on < 0 || len(names) < 2 {
		return false
	}
	open := chosen.ReplaceAllString(names[on], "")
	for i := at + 1; i < min(at+3, len(lines)); i++ {
		if name, is := strings.CutSuffix(lines[i].text, " tab"); is && (name == open || strings.HasSuffix(open, " "+name)) {
			lines[i].used = true
			if name != open {
				p.Title = strings.TrimSuffix(open, " "+name)
			}
			open = name
			break
		}
	}
	names[on] = open
	if p.Title == "" && on > 0 {
		p.Title, names, on = names[0], names[1:], on-1
	}
	for i, name := range names {
		p.Tabs = append(p.Tabs, Tab{Label: name, On: i == on})
	}
	lines[at].used = true
	return true
}

// fields finds the field that waits for text, named by the line above it.
func (p *Page) fields(lines []line) {
	for i := len(lines) - 1; i >= 0; i-- {
		m := field.FindStringSubmatch(lines[i].text)
		if m == nil || lines[i].used {
			continue
		}
		p.Input, lines[i].used = &Input{Value: m[1]}, true
		if i > 0 && lines[i-1].text != "" && !lines[i-1].used {
			p.Input.Label, lines[i-1].used = lines[i-1].text, true
		}
		return
	}
}

// letters finds the choices that have a letter each.
func (p *Page) letters(lines []line) {
	for i := range lines {
		if m := lettered.FindStringSubmatch(lines[i].text); m != nil {
			p.Options = append(p.Options, Choice{Label: m[2], Letter: m[1]})
			lines[i].used = true
		}
	}
}

// numbered finds the choices that have a number each. A line between them
// says more about the one before it, or names the group that follows.
func (p *Page) numbered(lines []line) (first, last int) {
	first, last = -1, -1
	group := ""
	for i := range lines {
		l := lines[i]
		m := numbered.FindStringSubmatch(l.text)
		if n := 0; m != nil && !l.used {
			if n, _ = strconv.Atoi(m[1]); first < 0 || n == p.Options[len(p.Options)-1].Number+1 {
				if first < 0 {
					first, p.Above = i, p.Above || n > 1
				}
				one := spoken(m[2])
				one.Number, one.Group = n, group
				p.Options, lines[i].used, last = append(p.Options, one), true, i
			}
		}
	}
	if first < 0 {
		return
	}
	for i, at := first+1, 0; i <= last; i++ {
		l := lines[i]
		switch {
		case numbered.MatchString(l.text) && l.used:
			at++
			if group != "" {
				p.Options[at].Group = group
			}
		case l.text == "" || l.used:
		case lines[i-1].text == "" || group != "" && lines[i-1].text == group:
			group, lines[i].used = l.text, true
		default:
			p.Options[at].Note, lines[i].used = strings.TrimSpace(p.Options[at].Note+" "+l.text), true
		}
	}
	// The first group has its heading right above the list.
	if group != "" && first > 1 && lines[first-1].text != "" && !lines[first-1].used && lines[first-2].text == "" {
		for i := range p.Options {
			if p.Options[i].Group != "" {
				break
			}
			p.Options[i].Group = lines[first-1].text
		}
		lines[first-1].used = true
	}
	return
}

// around takes the lines about one of them as a list one moves in, with the
// cursor at one of its lines.
func (p *Page) around(lines []line, y, at int) (first, last int) {
	free := func(i int) bool { return i >= 0 && i < len(lines) && !lines[i].used && lines[i].text != "" }
	if first, last = y, y; !free(y) {
		return -1, -1
	}
	for free(first - 1) {
		first--
	}
	for free(last + 1) {
		last++
	}
	// When the lines say how each thing stands, one that does not goes on
	// with the line above it.
	whole := !stated.MatchString(lines[y].text)
	for ; !whole && !stated.MatchString(lines[first].text); first++ {
	}
	for i := first; i <= last; i++ {
		lines[i].used = true
		if !whole && !stated.MatchString(lines[i].text) {
			one := &p.Options[len(p.Options)-1]
			one.Note += " " + lines[i].text
			continue
		}
		one := spoken(lines[i].text)
		one.At = i == at
		p.Options = append(p.Options, one)
	}
	return first, last
}

// spoken reads one line of a list whose state is said in words.
func spoken(text string) (c Choice) {
	text, off := strings.CutPrefix(text, "(disabled) ")
	c = Choice{Label: text}
	defer func() {
		if off && !strings.HasPrefix(c.Note, "Unavailable") {
			c.Note = strings.TrimSuffix("Unavailable: "+c.Note, ": ")
		}
	}()
	if m := stated.FindStringSubmatch(text); m != nil {
		switch c.Label = m[2]; m[1] {
		case "current", "selected":
			c.Current = true
		case "on", "checked":
			c.Check = "on"
		case "off", "not checked", "unchecked":
			c.Check = "off"
		default:
			c.Note = m[1]
		}
		if name, more, has := strings.Cut(c.Label, ", "); has && !c.Current {
			c.Label = name
			if c.Note != "" {
				c.Note += " · "
			}
			c.Note += more
		}
	} else if m := settled.FindStringSubmatch(text); m != nil {
		c.Label, c.Check, c.Note = m[1], m[2], m[4]
		if m[3] != "" {
			c.Note = strings.TrimSuffix("Unavailable: "+c.Note, ": ")
		}
	}
	if mark := current.FindString(c.Label); mark != "" && !c.Current {
		c.Current, c.Label = true, strings.TrimSpace(strings.Replace(c.Label, mark, "", 1))
	}
	return c
}
