package codex

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AMohamed0/relay/internal/chat"
)

// draftWait is how long Codex is given to say whether it took a draft. The
// window waits for that answer, so that a draft Codex turns down stays in
// the message box.
const draftWait = 8 * time.Second

// part is one piece of what the person sends, in Codex's own shape.
type part map[string]any

// steer is a message sent into a running turn: the ID Codex echoes it back
// under, the turn, and how it reads in the conversation.
type steer struct{ id, turn, text string }

// SendDraft sends a message with what the person attached to it, the way
// Codex's own terminal does: text, images and sound as input items, a file
// in the workspace by its path, and a skill by the path Codex itself listed
// for it. Nothing is written until every piece has been checked.
//
// With no turn running the draft starts one. During a turn it waits in
// Codex's own queue for the turn to end, and with Steer it goes into the
// running turn instead. A steer that arrives after its turn has ended is
// turned down by Codex: it must never start a turn of its own.
func (c *Chat) SendDraft(d chat.Draft) error {
	if err := d.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	running, ready, thread, root, turn := c.stdin != nil, c.ready, c.thread, c.root, c.turn
	skills, effort := c.commands.skills, c.commands.initialEffort
	c.mu.Unlock()
	switch {
	case !running:
		return errors.New("Codex is not running")
	case !ready:
		return errors.New("wait for Codex to finish opening this thread")
	case d.Steer && turn == "":
		return errors.New("Codex is not working, so there is no turn to steer. Send the message instead")
	}
	input, err := draftInput(d, root, skills)
	if err != nil {
		return err
	}
	id := rand.Text()
	params := map[string]any{"threadId": thread, "input": input, "clientUserMessageId": id}
	method := "turn/start"
	switch {
	case d.Steer:
		method, params["expectedTurnId"] = "turn/steer", turn
	case turn != "":
		method = "thread/queue/add"
	default:
		// Without this Codex keeps its reasoning to itself, and the
		// conversation has no thinking to show.
		params["summary"] = "auto"
		if effort != "" {
			params["effort"] = effort
		}
	}
	// The conversation shows what the person attached by name. What Codex
	// echoes back holds the files' contents.
	if len(d.Attachments) > 0 {
		c.mu.Lock()
		if c.drafts == nil {
			c.drafts = map[string]string{}
		}
		c.drafts[id] = d.Display()
		c.mu.Unlock()
	}
	if method == "thread/queue/add" {
		c.mu.Lock()
		if c.waiting == nil {
			c.waiting = map[string]chat.Draft{}
		}
		c.waiting[id] = d
		c.mu.Unlock()
	}
	if d.Steer {
		c.mu.Lock()
		c.steered = append(c.steered, steer{id, turn, d.Display()})
		c.mu.Unlock()
	}
	answered := make(chan error, 1)
	err = c.call(method, params, func(result json.RawMessage, no *refusal) {
		if no != nil {
			answered <- errors.New(no.Message)
			return
		}
		if method == "turn/start" {
			c.taken(result, nil)
		}
		answered <- nil
	})
	if err == nil {
		select {
		case err = <-answered:
		case <-time.After(draftWait):
			err = errors.New("Codex did not say whether it took the message. Check the conversation before sending it again")
		}
	}
	if err != nil {
		c.mu.Lock()
		delete(c.drafts, id)
		delete(c.waiting, id)
		c.steered = slices.DeleteFunc(c.steered, func(s steer) bool { return s.id == id })
		c.mu.Unlock()
		return err
	}
	if method == "turn/start" {
		c.resume()
	}
	return nil
}

// draftInput turns a draft into Codex's input items. The text comes first,
// with every path and skill the person picked marked as one piece of it, as
// the terminal marks them. Then come the items those marks stand for.
func draftInput(d chat.Draft, root string, skills []skill) ([]part, error) {
	text := d.Text
	var elements, items []part
	// mark adds a word to the text that stands for an attachment.
	mark := func(word string) {
		if text != "" && !strings.HasSuffix(text, "\n") && !strings.HasSuffix(text, " ") {
			text += " "
		}
		elements = append(elements, part{"byteRange": part{"start": len(text), "end": len(text) + len(word)}, "placeholder": word})
		text += word
	}
	for _, a := range d.Attachments {
		switch {
		case a.Kind == "skill":
			known := ""
			for _, s := range skills {
				if s.Name == a.Name && s.Enabled {
					known = s.Path
				}
			}
			if known == "" {
				return nil, errors.New("Codex does not list a skill named " + a.Name + " for this thread")
			}
			mark("$" + a.Name)
			items = append(items, part{"type": "skill", "name": a.Name, "path": known})
		case a.Kind == "copy":
			// It is named after the rest of the text.
		case a.Path != "":
			// A file or folder of the workspace goes by its path, which Codex reads itself.
			inside, err := filepath.Rel(root, a.Path)
			if err != nil || !filepath.IsAbs(a.Path) || !filepath.IsLocal(inside) || inside == "." || strings.ContainsAny(a.Path, "\r\n\x00") {
				return nil, errors.New("choose a file or folder in this workspace")
			}
			mark(inside)
			items = append(items, part{"type": "mention", "name": a.Name, "path": a.Path})
		case a.Kind == "image":
			switch a.MediaType {
			case "image/png", "image/jpeg", "image/gif", "image/webp":
			default:
				return nil, errors.New("Codex supports PNG, JPEG, GIF and WebP images")
			}
			items = append(items, part{"type": a.Kind, "url": "data:" + a.MediaType + ";base64," + a.Data})
		case a.Kind == "audio":
			items = append(items, part{"type": a.Kind, "url": "data:" + a.MediaType + ";base64," + a.Data})
		case a.Kind == "file" && a.MediaType == "text/plain":
			content, err := base64.StdEncoding.Strict().DecodeString(a.Data)
			if err != nil || !utf8.Valid(content) {
				return nil, errors.New(a.Name + " is not plain text Codex can read")
			}
			if text != "" {
				text += "\n\n"
			}
			text += a.Name + ":\n" + string(content)
		default:
			return nil, errors.New("Codex cannot take " + a.Name + ". Attach an image, sound or plain text, or mention a file of the workspace")
		}
	}
	if copies := d.Copies(); copies != "" {
		if text != "" {
			text += "\n\n"
		}
		text += copies
	}
	if elements == nil {
		elements = []part{}
	}
	input := make([]part, 0, len(items)+1)
	if text != "" {
		input = append(input, part{"type": "text", "text": text, "text_elements": elements})
	}
	return append(input, items...), nil
}
