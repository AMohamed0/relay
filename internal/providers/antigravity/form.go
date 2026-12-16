package antigravity

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// The window can show a flat form with single and multiple choice questions
// and one free-text field. Never present a partial form or a URL challenge.
type formSchema struct {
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

type formReply struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

func (s *formSchema) questions(message string) []chat.Question {
	if s.Type != "object" || message == "" {
		return nil
	}
	for _, key := range s.Required {
		if _, ok := s.Properties[key]; !ok {
			return nil
		}
	}
	var out []chat.Question
	free := false
	for _, key := range slices.Sorted(maps.Keys(s.Properties)) {
		f := s.Properties[key]
		if key == "" || key == "__proto__" || key == "constructor" || key == "prototype" || f.Format != "" {
			return nil
		}
		q := chat.Question{ID: key, Header: f.Title, Text: f.Description, Many: f.Type == "array"}
		if q.Header == "" {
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
			q.Options = append(q.Options, chat.Option{ID: option.Value, Label: option.Title})
		}
		out = append(out, q)
	}
	return out
}

func (c *Chat) form(m message, line []byte) {
	var r struct {
		Session string     `json:"sessionId"`
		Mode    string     `json:"mode"`
		Message string     `json:"message"`
		Schema  formSchema `json:"requestedSchema"`
	}
	id := "form:" + string(m.ID)
	_, duplicate := c.asks[id]
	if json.Unmarshal(m.Params, &r) != nil || r.Mode != "form" || r.Session != c.session || c.session == "" || duplicate {
		_ = c.write(frame{ID: m.ID, Error: &problem{Code: invalidParams, Message: "Invalid form request"}})
		return
	}
	questions := r.Schema.questions(r.Message)
	if len(questions) == 0 {
		_ = c.write(frame{ID: m.ID, Error: &problem{Code: invalidParams, Message: "Unsupported form fields"}})
		return
	}
	c.close()
	ask := chat.Ask{Kind: chat.AskQuestion, Title: "Has a question", Detail: r.Message, Questions: questions}
	item := chat.Item{ID: id, Kind: chat.KindAsk, Ask: &ask}
	c.asks[id] = approval{id: m.ID, item: item, form: &r.Schema}
	c.to.Put(item)
	c.to.Report(events.Event{Kind: events.ApprovalRequested, Provider: Provider, Session: c.session, Tool: "ask_question", Detail: r.Message, Digest: digest(line)})
	c.to.State(chat.State{Status: chat.StatusBlocked, Kind: "question"})
}

// formAnswer translates the labels the person picked back to ACP values.
func (c *Chat) formAnswer(p approval, a chat.Command) error {
	reply := formReply{Action: "decline"}
	said := "Skipped"
	if a.Option != "deny" {
		reply.Action, said = "accept", "Answered"
		data := map[string]any{}
		free := strings.TrimSpace(a.Text)
		for _, q := range p.item.Ask.Questions {
			switch {
			case len(q.Options) == 0:
				if free != "" {
					data[q.ID] = free
					free = ""
				}
			case len(a.Answers[q.ID]) > 0:
				var picked []string
				for _, label := range a.Answers[q.ID] {
					i := slices.IndexFunc(q.Options, func(o chat.Option) bool { return o.Label == label })
					if i < 0 || slices.Contains(picked, q.Options[i].ID) {
						return errors.New("choose one of the answers shown")
					}
					picked = append(picked, q.Options[i].ID)
				}
				switch {
				case q.Many:
					data[q.ID] = picked
				case len(picked) > 1:
					return errors.New("choose only one answer")
				case p.form.Properties[q.ID].Type == "boolean":
					data[q.ID] = picked[0] == "true"
				default:
					data[q.ID] = picked[0]
				}
			}
			if data[q.ID] == nil && slices.Contains(p.form.Required, q.ID) {
				return errors.New("answer the required questions first")
			}
		}
		if len(data) == 0 || free != "" || a.Option != "" {
			return errors.New("choose an answer or skip this form")
		}
		reply.Content = data
	}
	if err := c.write(frame{ID: p.id, Result: reply}); err != nil {
		return err
	}
	c.settle(a.Ask, said)
	if len(c.asks) == 0 {
		c.to.State(chat.State{Status: chat.StatusWorking})
	}
	return nil
}
