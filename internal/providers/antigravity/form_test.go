package antigravity

import (
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

const questions = `{"id":"q","method":"elicitation/create","params":{"sessionId":"` + conversation + `","mode":"form","message":"What should change?","requestedSchema":{"type":"object","properties":{"style":{"type":"string","oneOf":[{"const":"safe","title":"Careful"},{"const":"fast","title":"Quick"}]},"scope":{"type":"array","items":{"type":"string","enum":["desktop","server"]}},"notes":{"type":"string"}},"required":["style"]}}}`

func TestAFormWaitsForExplicitInput(t *testing.T) {
	c, told, typed := commandSession(t)
	if err := c.Send("ask me"); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	c.read([]byte(questions))
	item := told.items[told.order[len(told.order)-1]]
	if item.Ask == nil || item.Ask.Kind != chat.AskQuestion || len(item.Ask.Questions) != 3 || !item.Ask.Questions[1].Many || typed.Len() != 0 {
		t.Fatalf("form not shown: %+v, sent %q", item.Ask, typed.String())
	}
	if err := c.Send("Careful"); err != nil {
		t.Fatal(err)
	}
	if err := c.Answer(chat.Command{Ask: item.ID, Text: "do it"}); err == nil {
		t.Fatal("submitted an incomplete form")
	}
	if err := c.Answer(chat.Command{Ask: item.ID, Answers: map[string][]string{"style": {"someone else"}}}); err == nil || typed.Len() != 0 {
		t.Fatal("sent a choice the agent did not offer")
	}
	if err := c.Answer(chat.Command{Ask: item.ID, Text: "tests", Answers: map[string][]string{"style": {"Careful"}, "scope": {"desktop", "server"}}}); err != nil {
		t.Fatal(err)
	}
	same(t, "form response", written(typed), []string{`{"jsonrpc":"2.0","id":"q","result":{"action":"accept","content":{"notes":"tests","scope":["desktop","server"],"style":"safe"}}}`})
	if err := c.Answer(chat.Command{Ask: item.ID, Option: "deny"}); err == nil {
		t.Error("answered the same form twice")
	}
	same(t, "states", told.states, []string{"idle", "working", "blocked:question", "working"})
}

func TestDecliningAndCancellingAFormAreDifferent(t *testing.T) {
	c, told, typed := commandSession(t)
	if err := c.Send("ask me"); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	c.read([]byte(questions))
	if err := c.Answer(chat.Command{Ask: told.order[len(told.order)-1], Option: "deny"}); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(strings.Replace(questions, `"q"`, `"next"`, 1)))
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	same(t, "replies", written(typed), []string{`{"jsonrpc":"2.0","id":"q","result":{"action":"decline"}}`, stop, `{"jsonrpc":"2.0","id":"next","result":{"action":"cancel"}}`})
}

func TestOnlyTheCurrentSessionsSupportedFormsAreShown(t *testing.T) {
	c, told, typed := commandSession(t)
	for _, invalid := range []string{
		strings.Replace(questions, conversation, "other", 1),
		strings.Replace(questions, `"form"`, `"url"`, 1),
		strings.Replace(questions, `"notes":{"type":"string"}`, `"notes":{"type":"string","format":"password"}`, 1),
	} {
		typed.Reset()
		c.read([]byte(invalid))
		if !strings.Contains(typed.String(), `"error"`) || len(c.asks) != 0 || len(told.order) != 0 {
			t.Errorf("invalid form shown: %q sent %q", told.shown(), typed.String())
		}
	}
}

// agy's ask_question says only that it asks, puts the question in the choice
// field's title, and adds a free-text field that names the question again.
const agyQuestion = `{"id":"q","method":"elicitation/create","params":{"sessionId":"` + conversation + `","mode":"form","message":"The agent has a question.","requestedSchema":{"type":"object","properties":{` +
	`"answer":{"type":"string","title":"How should results return to the parent session?","enum":["Auto-feed","Inbox first"]},` +
	`"other":{"type":"string","title":"Other","description":"Optional free-form answer to: How should results return to the parent session?"}}}}}`

func TestAgysQuestionIsShownAsTheQuestion(t *testing.T) {
	c, told, typed := commandSession(t)
	if err := c.Send("ask me"); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	c.read([]byte(agyQuestion))
	item := told.items[told.order[len(told.order)-1]]
	const asked = "How should results return to the parent session?"
	if item.Ask == nil || item.Ask.Detail != asked || len(item.Ask.Questions) != 2 {
		t.Fatalf("form not shown as asked: %+v", item.Ask)
	}
	if q := item.Ask.Questions[0]; q.Header != "" || q.Text != asked || len(q.Options) != 2 {
		t.Errorf("question = %+v, want the title as its text and no header", q)
	}
	if q := item.Ask.Questions[1]; q.Header != "" || q.Text != "" || len(q.Options) != 0 {
		t.Errorf("free-text field = %+v, want it left to the window's own text box", q)
	}
	if err := c.Answer(chat.Command{Ask: item.ID, Text: "both"}); err != nil {
		t.Fatal(err)
	}
	same(t, "form response", written(typed), []string{`{"jsonrpc":"2.0","id":"q","result":{"action":"accept","content":{"other":"both"}}}`})
}
