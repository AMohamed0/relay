package claude

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AMohamed0/relay/internal/chat"
)

// SendDraft keeps attachments in Claude Code's native user message. In
// 2.1.348 only the final text block is parsed for references and commands.
// Give it only selected paths and advertised agents. When there are none,
// turn off parsing altogether unless the text explicitly names an @agent-.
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
	c.mu.Lock()
	agents := c.agents
	dir := c.Dir
	c.mu.Unlock()
	var blocks []map[string]any
	var mentions, copies []string
	for _, a := range d.Attachments {
		switch a.Kind {
		case "agent":
			if !slices.Contains(agents, a.Name) {
				return fmt.Errorf("agent %q is unavailable in this Claude Code session", a.Name)
			}
			// Claude also expands @agent-X as a file if agent-X exists.
			ref := "agent-" + a.Name
			if _, err := os.Lstat(filepath.Join(dir, ref)); !os.IsNotExist(err) {
				return fmt.Errorf("cannot mention %s because Claude Code may also read the workspace path %q", a.Name, ref)
			}
			mentions = append(mentions, "@"+ref)
		case "image":
			switch a.MediaType {
			case "image/png", "image/jpeg", "image/gif", "image/webp":
			default:
				return fmt.Errorf("Claude Code supports PNG, JPEG, GIF and WebP images (%s is not supported)", a.Name)
			}
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]string{
				"type": "base64", "media_type": a.MediaType, "data": a.Data,
			}})
		case "copy":
			if !slices.Contains(copies, filepath.Dir(a.Path)) {
				copies = append(copies, filepath.Dir(a.Path))
			}
		case "file", "mention":
			if a.Path != "" {
				rel, err := filepath.Rel(dir, a.Path)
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
	if len(copies) > 0 {
		// The person attached these, so Claude Code may read them as it reads
		// the workspace.
		for _, copied := range copies {
			if err := c.reach(copied); err != nil {
				return err
			}
		}
		blocks = append(blocks, map[string]any{"type": "text", "text": d.Copies()})
	}
	if len(mentions) > 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": strings.Join(mentions, "\n")})
	}
	return c.say(blocks, len(mentions) == 0)
}

// displayBlock shows the user's text, never the document contents or image
// bytes. Claude Code also uses this block form in resumed sessions.
func displayBlock(b content, imageIndex, imageTotal int) string {
	switch b.Type {
	case "image":
		if imageTotal > 1 {
			return fmt.Sprintf("[Image #%d]", imageIndex)
		}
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
		if _, ok := chat.CopyNamed(b.Text); ok {
			var names []string
			for line := range strings.SplitSeq(b.Text, "\n") {
				name, ok := chat.CopyNamed(line)
				if !ok {
					return b.Text
				}
				names = append(names, "["+name+"]")
			}
			return strings.Join(names, "\n")
		}
		if strings.HasPrefix(b.Text, `@"/`) || strings.HasPrefix(b.Text, "@agent-") {
			var refs []string
			for line := range strings.SplitSeq(b.Text, "\n") {
				switch {
				case strings.HasPrefix(line, "@agent-"):
					refs = append(refs, line)
				case strings.HasPrefix(line, `@"/`) && strings.HasSuffix(line, `"`):
					refs = append(refs, "["+filepath.Base(line[2:len(line)-1])+"]")
				default:
					return b.Text
				}
			}
			return strings.Join(refs, "\n")
		}
		return b.Text
	}
	return ""
}
