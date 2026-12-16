package antigravity

import (
	"encoding/json"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// The window can show a flat form with single and multiple choice questions
// and one free-text field. Never present a partial form or a URL challenge.
type formReply struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

func (c *Chat) form(m message, line []byte) {
	var r struct {
		Session string    `json:"sessionId"`
		Mode    string    `json:"mode"`
		Message string    `json:"message"`
		Schema  chat.Form `json:"requestedSchema"`
	}
	id := "form:" + string(m.ID)
	_, duplicate := c.asks[id]
	if json.Unmarshal(m.Params, &r) != nil || r.Mode != "form" || r.Session != c.session || c.session == "" || duplicate {
		_ = c.write(frame{ID: m.ID, Error: &problem{Code: invalidParams, Message: "Invalid form request"}})
		return
	}
	questions := r.Schema.Questions(r.Message)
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
		data, err := p.form.Content(p.item.Ask, a)
		if err != nil {
			return err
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
