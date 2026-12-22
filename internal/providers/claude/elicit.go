package claude

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// elicited takes in a form or a link an MCP server asks the person to fill in
// or open, through Claude Code. A form Relay can lay out is asked as
// questions; a link is shown with the server's message. A form it cannot lay
// out is declined at once, so that the server and Claude Code do not wait on
// an answer that will never come, and the person is told.
func (c *Chat) elicited(conversation string, m message, line []byte) {
	var r struct {
		Server  string     `json:"mcp_server_name"`
		Name    string     `json:"display_name"`
		Title   string     `json:"title"`
		Message string     `json:"message"`
		Mode    string     `json:"mode"`
		URL     string     `json:"url"`
		Schema  *chat.Form `json:"requested_schema"`
	}
	_ = json.Unmarshal(m.Request, &r)
	server := r.Name
	if server == "" {
		server = r.Server
	}
	id := "ask:" + m.RequestID
	waiting := request{id: m.RequestID, tool: "elicitation", kind: "question", main: true, held: true, labels: map[string]string{}}
	ask := chat.Ask{Kind: chat.AskQuestion, Title: "Has a question from " + server, Detail: strings.TrimSpace(r.Title + "\n" + r.Message)}
	switch {
	case r.Mode == "url" && secure(r.URL):
		ask.Kind, ask.Title, ask.Detail = chat.AskPermission, "Asks you to open a link for "+server, strings.TrimSpace(r.Message+"\n"+r.URL)
		ask.Options = []chat.Option{
			{ID: "accept", Label: "Accept", Style: chat.StyleAllow, Default: true},
			{ID: "decline", Label: "Decline", Style: chat.StyleDeny},
			{ID: "cancel", Label: "Cancel", Style: chat.StyleDeny},
		}
	case r.Schema != nil:
		ask.Questions = r.Schema.Questions(r.Message)
		waiting.form = r.Schema
	}
	if len(ask.Options) == 0 && len(ask.Questions) == 0 {
		_ = c.write(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "success", "request_id": m.RequestID, "response": map[string]any{"action": "decline"}}})
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Warn: true, Done: true,
			Text: server + " asked for a form Relay cannot show, so it was declined: " + strings.TrimSpace(r.Message)})
		return
	}
	for _, o := range ask.Options {
		waiting.labels[o.ID] = o.Label
	}
	item := chat.Item{ID: id, Kind: chat.KindAsk, Ask: &ask}
	c.mu.Lock()
	c.asks[id], c.shown[id] = waiting, item
	c.mu.Unlock()
	c.to.Put(item)
	c.to.Report(events.Event{Kind: events.ApprovalRequested, Provider: Provider, Session: conversation, Tool: "elicitation", Detail: ask.Detail, Digest: digest(line)})
	c.to.State(chat.State{Status: chat.StatusBlocked, Kind: "question"})
}

// elicitAnswer puts the person's answer to a form or a link in the form an
// MCP server takes: accept with what they filled in, decline, or cancel.
func elicitAnswer(asked request, ask *chat.Ask, a chat.Command) (map[string]any, string, error) {
	switch {
	case asked.form == nil && (a.Option == "accept" || a.Option == "decline" || a.Option == "cancel"):
		return map[string]any{"action": a.Option}, asked.labels[a.Option], nil
	case asked.form != nil && a.Option == optionDeny:
		return map[string]any{"action": "decline"}, "Skipped", nil
	case asked.form != nil:
		content, err := asked.form.Content(ask, a)
		if err != nil {
			return nil, "", err
		}
		return map[string]any{"action": "accept", "content": content}, "Answered", nil
	}
	return nil, "", errors.New("that is not one of the answers")
}

// secure says a link is a web address over HTTPS, the only kind shown.
func secure(link string) bool {
	scheme, rest, found := strings.Cut(link, ":")
	return found && strings.EqualFold(scheme, "https") && strings.HasPrefix(rest, "//") && len(rest) > 2
}
