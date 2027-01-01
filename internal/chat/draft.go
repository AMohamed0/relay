package chat

import (
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	MaxDraftBytes   = 6 << 20
	MaxDraftText    = 128 << 10
	MaxInputs       = 12
	MaxCommandBytes = 10 << 20
)

// Draft is an explicit message from the window, with optional referenced or
// pasted content. Data is base64 and is never part of the displayed text.
type Draft struct {
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments"`
	Steer       bool         `json:"steer"`
}

// Attachment is one thing that goes with a message. A file inside the
// workspace has its path from there, one that goes inside the message its
// contents in Data, and a copy Relay keeps of any other file its full path.
type Attachment struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
	Data      string `json:"data,omitempty"`
}

// Validate bounds the message on both ends of the socket.
func (d Draft) Validate() error {
	if strings.TrimSpace(d.Text) == "" && len(d.Attachments) == 0 {
		return errors.New("write a message or add an attachment first")
	}
	if len(d.Text) > MaxDraftText || len(d.Attachments) > MaxInputs {
		return errors.New("this draft has too much text or too many attachments")
	}
	total := 0
	for _, a := range d.Attachments {
		if strings.TrimSpace(a.Name) == "" || len(a.Name) > 512 || strings.ContainsAny(a.Name, "\r\n\x00") || len(a.Path) > 4096 {
			return errors.New("invalid attachment name or path")
		}
		switch a.Kind {
		case "mention":
			if a.Path == "" || a.Data != "" || a.MediaType != "" {
				return errors.New("choose a file or folder to mention")
			}
		case "copy":
			if !filepath.IsAbs(a.Path) || filepath.Clean(a.Path) != a.Path || strings.ContainsAny(a.Path, "\r\n\x00") || a.Data != "" || a.MediaType != "" {
				return errors.New("attach that file again")
			}
		case "skill", "agent":
			if a.Path != "" || a.Data != "" || a.MediaType != "" {
				return errors.New("select a skill or agent by name")
			}
		case "image", "audio", "video", "file":
			if a.Path != "" && (a.Data != "" || a.MediaType != "" || a.Kind != "file") {
				return errors.New("choose either a workspace file or an attachment")
			}
			if a.Path != "" {
				continue
			}
			if a.Data == "" || !validMedia(a.Kind, a.MediaType) {
				return errors.New("unsupported attachment type")
			}
			size := base64.StdEncoding.DecodedLen(len(a.Data))
			if size > MaxDraftBytes-total+2 {
				return errors.New("attachments are limited to 6 MB per message")
			}
			bytes, err := base64.StdEncoding.Strict().DecodeString(a.Data)
			if err != nil || len(bytes) == 0 {
				return errors.New("the attachment is unreadable")
			}
			total += len(bytes)
			if total > MaxDraftBytes {
				return errors.New("attachments are limited to 6 MB per message")
			}
		default:
			return errors.New("unknown attachment type")
		}
	}
	return nil
}

func validMedia(kind, mediaType string) bool {
	switch kind {
	case "image":
		switch mediaType {
		case "image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp", "image/tiff", "image/svg+xml":
			return true
		}
	case "audio":
		switch mediaType {
		case "audio/wav", "audio/x-wav", "audio/mpeg", "audio/mp4", "audio/ogg", "audio/webm":
			return true
		}
	case "video":
		switch mediaType {
		case "video/mp4", "video/webm", "video/quicktime", "video/x-matroska":
			return true
		}
	case "file":
		return mediaType == "application/pdf" || mediaType == "text/plain"
	}
	return false
}

// copyNote comes before the path of a file that Relay keeps a copy of.
const copyNote = "Attached file: "

// Copies tells the agent where the copies are of the files attached, one on
// each line, for it to open with its own tools. It is empty without any.
func (d Draft) Copies() string {
	var lines []string
	for _, a := range d.Attachments {
		if a.Kind == "copy" {
			lines = append(lines, copyNote+a.Path)
		}
	}
	return strings.Join(lines, "\n")
}

// CopyNamed reads one line of Copies back as the name of the file.
func CopyNamed(line string) (string, bool) {
	path, ok := strings.CutPrefix(line, copyNote)
	if !ok || !filepath.IsAbs(path) {
		return "", false
	}
	return filepath.Base(path), true
}

// Display describes the submitted draft without exposing attachment bytes or
// full paths in the transcript. Duplicate basenames are numbered so multiple
// images or files stay distinct. A provider can use its own display instead.
func (d Draft) Display() string {
	if len(d.Attachments) == 0 {
		return d.Text
	}
	counts := make(map[string]int, len(d.Attachments))
	for _, a := range d.Attachments {
		counts[filepath.Base(a.Name)]++
	}
	seen := make(map[string]int, len(counts))
	parts := make([]string, 0, 1+len(d.Attachments))
	if d.Text != "" {
		parts = append(parts, d.Text)
	}
	for _, a := range d.Attachments {
		base := filepath.Base(a.Name)
		seen[base]++
		if counts[base] > 1 {
			parts = append(parts, fmt.Sprintf("[%s #%d]", base, seen[base]))
		} else {
			parts = append(parts, "["+base+"]")
		}
	}
	return strings.Join(parts, "\n")
}
