package antigravity

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

type promptCapabilities struct {
	Image    bool `json:"image"`
	Audio    bool `json:"audio"`
	Embedded bool `json:"embeddedContext"`
}

// One ACP content block. Files selected inside the workspace are references,
// while pasted files carry their own bytes and have no local path.
type block struct {
	Type      string    `json:"type"`
	Text      string    `json:"text,omitempty"`
	URI       string    `json:"uri,omitempty"`
	Name      string    `json:"name,omitempty"`
	MediaType string    `json:"mimeType,omitempty"`
	Data      string    `json:"data,omitempty"`
	Resource  *resource `json:"resource,omitempty"`
}

type resource struct {
	URI       string `json:"uri"`
	MediaType string `json:"mimeType"`
	Text      string `json:"text,omitempty"`
	Blob      string `json:"blob,omitempty"`
}

func (c *Chat) attachment(a chat.Attachment) (block, error) {
	switch a.Kind {
	case "image", "audio":
		if a.Kind == "image" && !c.inputs.Image || a.Kind == "audio" && !c.inputs.Audio {
			return block{}, errors.New("this Antigravity session does not support that media type")
		}
		return block{Type: a.Kind, MediaType: a.MediaType, Data: a.Data}, nil
	case "video":
		if !c.inputs.Embedded {
			return block{}, errors.New("this Antigravity session does not support embedded video")
		}
		link := url.URL{Scheme: "attachment", Path: "/" + filepath.Base(a.Name)}
		return block{Type: "resource", Resource: &resource{URI: link.String(), MediaType: a.MediaType, Blob: a.Data}}, nil
	case "mention", "file":
		if a.Path != "" {
			resolved := a.Path
			allowed := false
			if filepath.IsAbs(resolved) {
				for _, root := range append([]string{c.Dir}, c.extraDirs...) {
					if root == "" {
						continue
					}
					if rel, err := filepath.Rel(root, resolved); err == nil && filepath.IsLocal(rel) {
						allowed = true
						break
					}
				}
			} else if filepath.IsLocal(resolved) {
				resolved = filepath.Join(c.Dir, resolved)
				allowed = true
			}
			if !allowed {
				return block{}, errors.New("choose a file or folder in this workspace")
			}
			link := url.URL{Scheme: "file", Path: resolved}
			return block{Type: "resource_link", URI: link.String(), Name: a.Name}, nil
		}
		if !c.inputs.Embedded {
			return block{}, errors.New("this Antigravity session does not support embedded files")
		}
		link := url.URL{Scheme: "attachment", Path: "/" + filepath.Base(a.Name)}
		file := &resource{URI: link.String(), MediaType: a.MediaType}
		if a.MediaType == "text/plain" {
			raw, err := base64.StdEncoding.Strict().DecodeString(a.Data)
			if err != nil || !utf8.Valid(raw) {
				return block{}, errors.New("the attached text file must use UTF-8")
			}
			file.Text = string(raw)
		} else {
			file.Blob = a.Data
		}
		return block{Type: "resource", Resource: file}, nil
	default:
		return block{}, errors.New("choose an Antigravity skill from the command menu")
	}
}

// agy recognizes commands in a prompt even before it announces them. Treat
// any leading /name as a possible command, but leave paths like /tmp/x alone.
func commandLike(text string) bool {
	if !strings.HasPrefix(strings.TrimSpace(text), "/") {
		return false
	}
	fields := strings.Fields(text)
	return len(fields) > 0 && len(fields[0]) > 1 && !strings.Contains(fields[0][1:], "/")
}

func (c *Chat) Send(text string) error {
	return c.SendDraft(chat.Draft{Text: text})
}

// SendDraft sends a message, queues it behind an earlier one, or steers an
// active turn. A late steer must not start a fresh turn.
func (c *Chat) SendDraft(d chat.Draft) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if commandLike(d.Text) {
		return errCommand
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stdin == nil && !c.away() {
		return errGone
	}
	if c.menu.changing {
		return errChanging
	}
	if d.Steer && (c.turn == nil || c.turn.stopping || len(c.asks) > 0) {
		return errors.New("you can steer only while Antigravity is working and has no unanswered request")
	}
	if c.ready && (c.turn == nil || d.Steer) {
		return c.dispatch(d)
	}
	if c.greeted || c.away() {
		for _, a := range d.Attachments {
			if a.Kind == "copy" {
				continue
			}
			if _, err := c.attachment(a); err != nil {
				return err
			}
		}
	}
	d.Attachments = slices.Clone(d.Attachments)
	c.queue = append(c.queue, d)
	c.publishAround()
	if c.session == "" && c.greeted && !c.opening {
		// The person may have signed in since the last request.
		c.open()
	}
	return nil
}

// SteerQueued sends all queued messages straight into the active turn instead
// of waiting for the turn to end.
func (c *Chat) SteerQueued() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stdin == nil {
		return errGone
	}
	if c.menu.changing {
		return errChanging
	}
	if !c.ready || c.turn == nil || c.turn.stopping || len(c.asks) > 0 {
		return errors.New("you can steer only while Antigravity is working and has no unanswered request")
	}
	if len(c.queue) == 0 {
		return errors.New("there are no queued messages to send")
	}
	for len(c.queue) > 0 {
		d := c.queue[0]
		if err := c.dispatch(d); err != nil {
			c.publishAround()
			return err
		}
		c.queue[0] = chat.Draft{}
		c.queue = c.queue[1:]
	}
	c.publishAround()
	return nil
}

func (c *Chat) advance() {
	for c.ready && c.turn == nil && len(c.queue) > 0 {
		d := c.queue[0]
		c.queue[0] = chat.Draft{}
		c.queue = c.queue[1:]
		c.publishAround()
		if err := c.dispatch(d); err != nil {
			c.notice("Antigravity did not receive your queued message. "+err.Error(), true)
		}
	}
}

func (c *Chat) dispatch(d chat.Draft) error {
	if commandLike(d.Text) {
		return errCommand
	}
	parts := make([]block, 0, len(d.Attachments)+1)
	if strings.TrimSpace(d.Text) != "" {
		parts = append(parts, block{Type: "text", Text: d.Text})
	}
	for _, a := range d.Attachments {
		if a.Kind == "copy" {
			continue
		}
		part, err := c.attachment(a)
		if err != nil {
			return err
		}
		parts = append(parts, part)
	}
	if copies := d.Copies(); copies != "" {
		parts = append(parts, block{Type: "text", Text: copies})
	}
	return c.prompt(d, parts)
}

func (c *Chat) prompt(d chat.Draft, parts []block) error {
	offset := c.logPosition()
	err := c.call("session/prompt", struct {
		Session string  `json:"sessionId"`
		Prompt  []block `json:"prompt"`
	}{c.session, parts}, c.ended)
	if err != nil {
		return err
	}
	id := rand.Text()
	// agy may still be writing the message a steer lands in, so there is no
	// going back to just before one.
	after := ""
	if c.turn == nil {
		after = c.point
		c.turn = &turn{id: id, logOffset: offset}
		c.turns++
		c.to.Report(events.Event{Kind: events.PromptSubmitted, Provider: Provider, Session: c.session, Turn: id, Digest: digest([]byte("prompt " + id))})
		c.to.State(chat.State{Status: chat.StatusWorking})
	} else {
		c.close()
	}
	c.turn.pending++
	itemID := "user:" + id
	c.userMessages = append(c.userMessages, userMessage{itemID: itemID, after: after, text: d.Text})
	c.point = ""
	c.to.Put(chat.Item{ID: itemID, Kind: chat.KindUser, Text: d.Display(), Done: true})
	return nil
}
