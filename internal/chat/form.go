package chat

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Form is a form an MCP server asks the person to fill in, in the shape of
// the JSON schema its request names. Only flat forms are asked: choices,
// yes or no, lists of choices, and one field of free text.
type Form struct {
	Type       string               `json:"type"`
	Properties map[string]formField `json:"properties"`
	Required   []string             `json:"required"`
}

type formField struct {
	Type        string       `json:"type"`
	Format      string       `json:"format"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Enum        []string     `json:"enum"`
	OneOf       []formChoice `json:"oneOf"`
	Items       *struct {
		Type  string       `json:"type"`
		Enum  []string     `json:"enum"`
		AnyOf []formChoice `json:"anyOf"`
	} `json:"items"`
}

type formChoice struct {
	Value string `json:"const"`
	Title string `json:"title"`
}

// Questions lays a form out as questions the window can ask, with the
// message, if any, leading the first question's text. A field's title is a
// short header unless it reads as the question itself, when it leads the
// text. A form with any field that cannot be asked that way has none, and
// is to be turned down.
func (s *Form) Questions(message string) []Question {
	if s.Type != "object" {
		return nil
	}
	for _, key := range s.Required {
		if _, ok := s.Properties[key]; !ok {
			return nil
		}
	}
	var out []Question
	free := false
	for _, key := range slices.Sorted(maps.Keys(s.Properties)) {
		f := s.Properties[key]
		if key == "" || key == "__proto__" || key == "constructor" || key == "prototype" || f.Format != "" {
			return nil
		}
		q := Question{ID: key, Header: f.Title, Text: f.Description, Many: f.Type == "array"}
		if spoken(f.Title) {
			q.Header, q.Text = "", strings.TrimSpace(f.Title+" "+f.Description)
		} else if q.Header == "" {
			q.Header = key
		}
		if len(out) == 0 {
			q.Text = strings.TrimSpace(message + " " + q.Text)
		}
		values, choices := f.Enum, f.OneOf
		switch f.Type {
		case "boolean":
			choices = []formChoice{{"true", "Yes"}, {"false", "No"}}
		case "array":
			if f.Items == nil || f.Items.Type != "string" {
				return nil
			}
			values, choices = f.Items.Enum, f.Items.AnyOf
		case "string":
			if len(values)+len(choices) == 0 {
				if free {
					return nil
				}
				free = true
				q.Text = strings.TrimSpace(q.Text + " Enter text below. Do not include secrets.")
			}
		default:
			return nil
		}
		for _, v := range values {
			choices = append(choices, formChoice{v, v})
		}
		if q.Many && len(choices) == 0 {
			return nil
		}
		seen := map[string]bool{}
		for _, option := range choices {
			if option.Value == "" || option.Title == "" || seen[option.Title] {
				return nil
			}
			seen[option.Title] = true
			q.Options = append(q.Options, Option{ID: option.Value, Label: option.Title})
		}
		out = append(out, q)
	}
	return out
}

// Description is what the form says about one of its fields.
func (s *Form) Description(key string) string {
	return s.Properties[key].Description
}

// spoken says whether a field's title is a question or a sentence rather
// than a header: it asks, or is too long to sit in a chip.
func spoken(title string) bool {
	title = strings.TrimSpace(title)
	return strings.HasSuffix(title, "?") || utf8.RuneCountInString(title) > 32
}

// Content is what the person answered, by field, as the form's server
// takes it: the values of the choices they picked, and what they wrote.
func (s *Form) Content(ask *Ask, a Command) (map[string]any, error) {
	data := map[string]any{}
	free := strings.TrimSpace(a.Text)
	for _, q := range ask.Questions {
		switch {
		case len(q.Options) == 0:
			if free != "" {
				data[q.ID] = free
				free = ""
			}
		case len(a.Answers[q.ID]) > 0:
			var picked []string
			for _, label := range a.Answers[q.ID] {
				i := slices.IndexFunc(q.Options, func(o Option) bool { return o.Label == label })
				if i < 0 || slices.Contains(picked, q.Options[i].ID) {
					return nil, errors.New("choose one of the answers shown")
				}
				picked = append(picked, q.Options[i].ID)
			}
			switch {
			case q.Many:
				data[q.ID] = picked
			case len(picked) > 1:
				return nil, errors.New("choose only one answer")
			case s.Properties[q.ID].Type == "boolean":
				data[q.ID] = picked[0] == "true"
			default:
				data[q.ID] = picked[0]
			}
		}
		if data[q.ID] == nil && slices.Contains(s.Required, q.ID) {
			return nil, errors.New("answer the required questions first")
		}
	}
	if len(data) == 0 || free != "" || a.Option != "" {
		return nil, errors.New("choose an answer or skip this form")
	}
	return data, nil
}
