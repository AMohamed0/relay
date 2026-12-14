package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// Usage asks the Antigravity CLI what is left of the account's quota. The
// command only reads the quota: it starts no conversation and uses none of
// the allowance. executable is the absolute path to agy.
//
// "agy usage --json" was verified against Antigravity CLI 1.5.30. Its output
// from that version is in tests/fixtures.
func Usage(ctx context.Context, executable string) ([]usage.Reading, error) {
	if !filepath.IsAbs(executable) {
		return nil, errors.New("antigravity: usage needs an absolute executable path")
	}
	output, err := exec.CommandContext(ctx, executable, "usage", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("antigravity: usage: %w", err)
	}
	return ParseUsage(output, time.Now())
}

// windows maps Antigravity's names for the windows to the keys Relay uses
// for every provider.
var windows = map[string]string{"5h": usage.FiveHour, "weekly": usage.Week}

// ParseUsage reads the output of "agy usage --json", taken at the given time.
// Antigravity keeps a 5-hour and a weekly limit for each group of models, and
// reports each as the fraction that is left.
//
// The output does not name the account, so the readings are filed under
// usage.LocalAccount. A limit nobody has drawn on yet has no reset time.
func ParseUsage(output []byte, read time.Time) ([]usage.Reading, error) {
	var report struct {
		Status  string `json:"status"`
		Command struct {
			Name string `json:"name"`
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						Name      string   `json:"name"`
						Window    string   `json:"window"`
						Remaining *float64 `json:"remaining_fraction"`
						Reset     string   `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(output, &report); err != nil {
		return nil, fmt.Errorf("antigravity: malformed usage output: %w", err)
	}
	if report.Status != "SUCCESS" || report.Command.Name != "usage" {
		return nil, fmt.Errorf("antigravity: usage output is %q for %q, not a quota report", report.Status, report.Command.Name)
	}
	var out []usage.Reading
	for _, group := range report.Command.Data.Groups {
		for _, bucket := range group.Buckets {
			if bucket.Window == "" || bucket.Remaining == nil || *bucket.Remaining < 0 || *bucket.Remaining > 1 {
				return nil, fmt.Errorf("antigravity: usage output has no usable amount for %q", bucket.Name)
			}
			r := usage.Reading{Provider: Provider, Account: usage.LocalAccount, Group: group.Name,
				Key: bucket.Window, Label: bucket.Name, Left: *bucket.Remaining * 100, Verified: true, Read: read}
			if key, ok := windows[bucket.Window]; ok {
				r.Key = key
			}
			if r.Label == "" {
				r.Label = bucket.Window
			}
			if bucket.Reset != "" {
				reset, err := time.Parse(time.RFC3339, bucket.Reset)
				if err != nil {
					return nil, fmt.Errorf("antigravity: usage output has a reset time Relay cannot read for %q: %w", bucket.Name, err)
				}
				r.Reset = reset
			}
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("antigravity: usage output names no limits")
	}
	return out, nil
}
