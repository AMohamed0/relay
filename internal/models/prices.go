package models

import "strings"

// APIPrice estimates the standard text price in USD. Input includes cache
// reads. The tools do not break out every write, service tier or long-context
// surcharge. An unknown model has no estimate, even if its name looks similar.
// Rates per million tokens, checked 2026-12-22:
// https://developers.openai.com/api/docs/pricing
// https://aistudio.google.com/docs/pricing
// https://platform.claude.com/docs/en/about-claude/pricing
func APIPrice(model string, input, cached, output int64) float64 {
	for _, level := range []string{"-low", "-medium", "-high", "-xhigh"} {
		if (strings.HasPrefix(model, "gemini-") || strings.HasPrefix(model, "claude-")) && strings.HasSuffix(model, level) {
			model = strings.TrimSuffix(model, level)
			break
		}
	}
	var in, read, out float64
	switch model {
	case "gpt-6.3-astra", "gpt-6.2-astra":
		in, read, out = 8, .4, 40
	case "gpt-6-astra":
		in, read, out = 10, 1, 50
	case "gpt-5.6-luna":
		in, read, out = .2, .02, 1.2
	case "gpt-5.6-terra":
		in, read, out = 2, .2, 12
	case "gpt-5.6-sol":
		in, read, out = 5, .5, 30
	case "gpt-6-sol":
		in, read, out = 2, .2, 10
	case "gpt-6.2-sol", "gpt-6.1-sol":
		in, read, out = 2, .1, 10
	case "gpt-6.1-terra":
		in, read, out = 1, .05, 5
	case "gpt-6-luna":
		in, read, out = .1, .01, .5
	case "gemini-4-neon":
		in, read, out = 3, .15, 15
	case "gemini-4-carbon":
		in, read, out = 4, .2, 20
	case "gemini-4-hydrogen", "gemini-helium":
		in, read, out = 1.5, .075, 7.5
	case "claude-opus-5-5", "claude-opus-5-6":
		in, read, out = 4, .2, 20
	case "claude-sonnet-5-5", "claude-sonnet-5-6":
		in, read, out = 2, .1, 10
	case "claude-fable-5-2":
		in, read, out = 8, .2, 40
	default:
		return 0
	}
	cached = min(max(0, cached), max(0, input))
	return (float64(max(0, input)-cached)*in + float64(cached)*read + float64(max(0, output))*out) / 1e6
}
