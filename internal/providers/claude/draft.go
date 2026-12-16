package claude

import (
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/AMohamed0/relay/internal/chat"
)

// SendDraft keeps attachments in Claude Code's native user message. In
// 2.1.347 only the final text block is parsed for file references and
// commands. Give it only the paths picked in the window and checked by the
// desktop service. When there are none, turn off parsing altogether.
func (c *Chat) SendDraft(d chat.Draft) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if d.Steer {
		return errors.New("stop the turn first to redirect Claude Code immediately")
	}
	if len(d.Attachments) == 0 {
		return c.Send(d.Text)
	}
	var blocks []map[string]any
	var mentions []string
	for _, a := range d.Attachments {
		switch a.Kind {
		case "image":
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]string{
				"type": "base64", "media_type": a.MediaType, "data": a.Data,
			}})
		case "file", "mention":
			if a.Path != "" {
				rel, err := filepath.Rel(c.Dir, a.Path)
				if err != nil || !filepath.IsLocal(rel) || rel == "." || !filepath.IsAbs(a.Path) {
					return errors.New("choose a file or folder in this workspace")
				}
				if strings.ContainsAny(a.Path, "\"\r\n\x00\\") {
					return errors.New("choose a workspace path without quotes, backslashes or line breaks")
				}
				mentions = append(mentions, `@"`+a.Path+`"`)
				continue
			}
			source := map[string]string{"type": "base64", "media_type": a.MediaType, "data": a.Data}
			switch a.MediaType {
			case "text/plain":
				data, err := base64.StdEncoding.Strict().DecodeString(a.Data)
				if err != nil || !utf8.Valid(data) {
					return errors.New("choose a UTF-8 text file")
				}
				source["type"], source["data"] = "text", string(data)
			case "application/pdf":
			default:
				return errors.New("choose a PDF or plain text file")
			}
			blocks = append(blocks, map[string]any{"type": "document", "title": filepath.Base(a.Name), "source": source})
		default:
			return fmt.Errorf("attachment %q is not supported by Claude Code", a.Name)
		}
	}
	if d.Text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": d.Text})
	}
	if len(mentions) > 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": strings.Join(mentions, "\n")})
	}
	return c.say(blocks, len(mentions) == 0)
}

// displayBlock shows the user's text, never the document contents or image
// bytes. Claude Code also uses this block form in resumed sessions.
func displayBlock(b content) string {
	switch b.Type {
	case "image":
		return "[Image]"
	case "document":
		if b.Title != "" {
			return "[" + filepath.Base(b.Title) + "]"
		}
		return "[Document]"
	case "text":
		if !said(b.Text) {
			return ""
		}
		if strings.HasPrefix(b.Text, `@"/`) {
			var files []string
			for line := range strings.SplitSeq(b.Text, "\n") {
				if !strings.HasPrefix(line, `@"/`) || !strings.HasSuffix(line, `"`) {
					return b.Text
				}
				files = append(files, "["+filepath.Base(line[2:len(line)-1])+"]")
			}
			return strings.Join(files, "\n")
		}
		return b.Text
	}
	return ""
}
