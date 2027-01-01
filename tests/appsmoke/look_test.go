package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// pickTheme is a step that takes a theme from the open menu in the sidebar.
func pickTheme(name string) string {
	return fmt.Sprintf(`const item = [...document.querySelectorAll(".thememenu [role=menuitemradio]")].find((one) => one.textContent.trim() === %q);
if (!item) throw new Error("the menu has no theme named %s");
item.click();`, name, name)
}

// words measures what is on the page over a wallpaper, against the part of it
// that is hardest to read on: how well each kind of text stands out, and how
// far apart the colours of the states are to the eye.
const words = `window.words = (spot) => {
  const style = getComputedStyle(document.body);
  const token = (name) => style.getPropertyValue(name).trim();
  const rgb = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));
  const linear = (x) => (x / 255 <= 0.04045 ? x / 255 / 12.92 : ((x / 255 + 0.055) / 1.055) ** 2.4);
  const light = (c) => 0.2126 * linear(c[0]) + 0.7152 * linear(c[1]) + 0.0722 * linear(c[2]);
  const contrast = (a, b) => { const [x, y] = [light(a), light(b)].sort((m, n) => m - n); return (y + 0.05) / (x + 0.05); };
  const over = (c, under, share) => c.map((x, i) => x * share + under[i] * (1 - share));
  const share = (name) => (spot ? parseFloat(token(name)) / 100 : 1);
  // The colours are read where they are solid: a dialog has them so.
  const solid = (name) => rgb(token("--o-" + name) || token("--" + name));
  const side = over(solid("side"), spot ?? [0, 0, 0], share("--veil-page"));
  const page = over(solid("base"), side, share("--veil-base"));
  let least = ["", 99];
  for (const name of ["text", "fg", "muted", "dim", "accent", "orange", "blue", "red", "green"]) {
    // Nothing in the sidebar is written in the accent.
    for (const ground of name === "accent" ? [page] : [side, page]) {
      const got = contrast(rgb(token("--" + name)), ground);
      if (got < least[1]) least = [name, got];
    }
  }
  const lab = (h) => {
    const [r, g, b] = rgb(h).map(linear);
    const l = Math.cbrt(0.4122 * r + 0.5363 * g + 0.0515 * b), m = Math.cbrt(0.2119 * r + 0.6807 * g + 0.1074 * b), s = Math.cbrt(0.0883 * r + 0.2817 * g + 0.63 * b);
    return [0.2105 * l + 0.7936 * m - 0.0041 * s, 1.978 * l - 2.4286 * m + 0.4506 * s, 0.026 * l + 0.7828 * m - 0.8087 * s];
  };
  let close = ["", 9];
  const states = ["orange", "red", "green", "blue"];
  for (const a of states) for (const b of states) {
    if (a >= b) continue;
    const from = lab(token("--" + a)), to = lab(token("--" + b));
    const apart = Math.hypot(...from.map((x, i) => x - to[i]));
    if (apart < close[1]) close = [a + " and " + b, apart];
  }
  return { least: least[0], contrast: least[1], pair: close[0], apart: close[1], over: document.body.classList.contains("over") };
};`

func TestThemesAndWallpapersInTheWindow(t *testing.T) {
	if os.Getenv("RELAY_PROOF_WAILS") == "" {
		t.Skip("set RELAY_PROOF_WAILS=1 to run the window test")
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	program, reporter := build(t, ctx)
	support, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(support) })
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "RELAY_SMOKE_SUPPORT="+support, "RELAY_SMOKE_SOCKET="+core.Socket,
		"RELAY_SMOKE_PROVIDERS="+t.TempDir(), "RELAY_SMOKE_HOME="+home, "RELAY_REPORTER="+reporter)
	p, quit := launch(t, ctx, program, env, true)
	defer func() { quit() }()

	// reopen quits Relay and opens it again on a layout saved earlier.
	reopen := func(layout string) {
		t.Helper()
		// Every state update saves the live layout. Leave the app page before
		// writing the next one so an update during shutdown cannot replace it.
		p.run(`location.replace("/__smoke/blank")`, time.Second)
		p.until("the app page unloaded", `document.title === "Blank" && location.pathname === "/__smoke/blank"`)
		p.do(fmt.Sprintf(`localStorage.setItem("relay.layout.v1", %q)`, layout))
		quit()
		p, quit = launch(t, ctx, program, env, false)
		p.until("the sidebar", `smoke.button("Switch theme")`)
		p.do(words)
	}
	saved := func(key string) string {
		t.Helper()
		return p.read(`JSON.parse(localStorage.getItem("relay.layout.v1"))` + key)
	}
	shows := func(what, theme string) {
		t.Helper()
		p.until(what, fmt.Sprintf(`smoke.button("Switch theme").textContent.trim() === %q`, theme))
	}
	settings := func() {
		t.Helper()
		p.do(`smoke.click("Settings")`)
		p.until("the look in Settings", `document.querySelector("dialog[open] .looks")`)
	}
	choose := func(name string) {
		t.Helper()
		p.do(fmt.Sprintf(`const label = [...document.querySelectorAll("dialog[open] .looks fieldset label")].find((one) => one.textContent.trim() === %q);
if (!label) throw new Error("Settings does not offer %s");
label.querySelector("input").click();`, name, name))
	}

	// A new window has Midnight over Ridges.
	p.until("the sidebar", `smoke.button("Switch theme")`)
	shows("Midnight", "Midnight")
	p.until("the wallpaper showing through", `document.body.classList.contains("over")`)

	// A theme chosen before there were wallpapers is still the theme.
	reopen(`{"theme":"paper","rail":true,"inspector":true}`)
	shows("the theme from before", "Paper")
	p.until("its light page", `document.body.classList.contains("light") && document.body.classList.contains("over")`)

	// The menu works from the keyboard and gives the focus back.
	p.do(`smoke.click("Switch theme")`)
	p.until("the theme in use focused", `document.activeElement.getAttribute("aria-checked") === "true" && document.activeElement.textContent.trim() === "Paper"`)
	p.do(`document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true })); document.activeElement.click()`)
	shows("the next theme", "Harbour")
	p.until("the menu closed and its button focused", `!document.querySelector(".thememenu") && document.activeElement === smoke.button("Switch theme")`)

	// What is tried in Settings shows at once, and is gone unless it is saved.
	settings()
	choose("Graphite")
	choose("None")
	p.until("Graphite with nothing behind it", `document.body.classList.contains("theme-graphite") && !document.body.classList.contains("over")`)
	p.do(`smoke.click("Cancel")`)
	p.until("the look from before", `!document.querySelector("dialog[open]") && document.body.classList.contains("theme-harbour") && document.body.classList.contains("over")`)

	// A colour changed in one of Relay's themes makes a theme of the person's own.
	settings()
	p.do(`smoke.fill("Accent colour code", "#C2185B")`)
	p.until("a theme of their own", `smoke.field("Name").value === "My theme"`)
	p.do(`smoke.fill("Name", "Rose")`)
	p.do(`smoke.click("Paste a theme")`)
	p.do(`smoke.fill("A Ghostty theme", "not a theme"); smoke.click("Use this theme")`)
	p.until("what is wrong with it", `smoke.text("dialog[open] .looks .problem").join().includes("needs a background")`)
	p.do("smoke.fill(\"A Ghostty theme\", `# Ayu\npalette = 0=#171b24\npalette = 4=#53bdfa\nbackground = #1f2430\nforeground = cccac2\n`); smoke.click(\"Use this theme\")")
	p.until("the Ghostty theme", `smoke.field("Background colour code").value === "#1f2430" && smoke.field("Sidebar colour code").value === "#171b24" && smoke.field("Text colour code").value === "#cccac2" && smoke.field("Accent colour code").value === "#53bdfa"`)
	p.do(`smoke.fill("Name", "Ayu")`)
	p.do(`smoke.click("Paste a theme")`)
	p.do("smoke.fill(\"A Ghostty theme\", `" + iterm + "`); smoke.click(\"Use this theme\")")
	p.until("the iTerm2 preset", `smoke.field("Background colour code").value === "#fdf6e3" && smoke.field("Text colour code").value === "#336699" && document.body.classList.contains("light")`)
	p.do(`smoke.fill("Name", "Solar")`)
	p.do(`smoke.click("Save settings")`)
	p.until("Settings closed", `!document.querySelector("dialog[open]")`)
	shows("the saved theme", "Solar")
	if got := saved(`.themes.map((one) => one.name).join()`); got != `"Rose,Ayu,Solar"` {
		t.Errorf("the themes kept are %s", got)
	}

	// A theme of the person's own can be deleted, and Midnight takes its place.
	settings()
	p.do(`smoke.click("Delete theme")`)
	p.do(`smoke.click("Save settings")`)
	p.until("Settings closed again", `!document.querySelector("dialog[open]")`)
	shows("Midnight in its place", "Midnight")

	// Over any wallpaper, in every theme, the words can be read and the states told apart.
	folder := filepath.Join(support, "wallpaper")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	dot := image.NewGray(image.Rect(0, 0, 4, 4))
	dot.Set(0, 0, color.White)
	for _, one := range []struct{ name, layout, dark, light string }{
		{"none", `{"wallpaper":"none"}`, "null", "null"},
		{"Ridges", `{"wallpaper":"ridges"}`, "[120,153,174]", "[74,77,124]"},
		{"a white picture", own("00000000000000aa", 235, 255), "[235,235,235]", "[255,255,255]"},
		{"a picture with both", own("00000000000000bb", 0, 255), "[0,0,0]", "[255,255,255]"},
		{"a black picture", own("00000000000000cc", 0, 20), "[0,0,0]", "[20,20,20]"},
	} {
		var picture string
		if at := strings.Index(one.layout, `"file":"`); at >= 0 {
			picture = one.layout[at+8 : at+28]
			file, err := os.Create(filepath.Join(folder, picture))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(file, dot); err != nil {
				t.Fatal(err)
			}
			file.Close()
		}
		reopen(one.layout)
		if picture != "" {
			if got := saved(".own?.file"); got != fmt.Sprintf("%q", picture) {
				t.Fatalf("the window opened %s, want %s for %s", got, picture, one.name)
			}
		}
		themes := []string{"Midnight", "Graphite", "Paper", "Harbour", "Clay"}
		if one.dark != "null" {
			themes = append(themes, "From wallpaper")
		}
		for _, theme := range themes {
			p.do(`smoke.click("Switch theme")`)
			p.do(pickTheme(theme))
			shows(theme, theme)
			var got struct {
				Least, Pair     string
				Contrast, Apart float64
				Over            bool
			}
			answer := p.read(fmt.Sprintf(`words(document.body.classList.contains("light") ? %s : %s)`, one.dark, one.light))
			if err := json.Unmarshal([]byte(answer), &got); err != nil {
				t.Fatal(err)
			}
			if got.Over != (one.dark != "null") {
				t.Errorf("%s over %s: see-through is %v", theme, one.name, got.Over)
			}
			if got.Contrast < 4.5 {
				t.Errorf("%s over %s: %s reads at %.2f to 1, want 4.5", theme, one.name, got.Least, got.Contrast)
			}
			if got.Apart < 0.05 {
				t.Errorf("%s over %s: %s are %.3f apart, too alike", theme, one.name, got.Pair, got.Apart)
			}
		}
	}

	// A picture that is gone gives way to Ridges.
	reopen(own("00000000000000dd", 0, 255))
	p.until("Ridges in place of a picture that is gone", `JSON.parse(localStorage.getItem("relay.layout.v1")).wallpaper === "ridges"`)
	if got := saved(`.own`); got != "null" {
		t.Errorf("the picture that is gone is still remembered as %s", got)
	}

	// A layout that was tampered with opens as Relay's own.
	reopen(`{"theme":"own-1","themes":[{"id":"own-1","name":"x","base":"red;}","side":"#000000","text":"#ffffff","accent":"#ffffff","solid":"#ffffff"}],"wallpaper":"own","own":{"kind":"page","file":"../relay.db"},"show":900,"cards":"all"}`)
	shows("Midnight", "Midnight")
	if got := p.read(`document.body.style.getPropertyValue("--veil-card")`); got != `"20.0%"` {
		t.Errorf("the cards' clearness came back as %s", got)
	}
}

// own is a saved layout with a picture of the person's own, from dark to light.
func own(id string, dark, light int) string {
	return fmt.Sprintf(`{"wallpaper":"own","own":{"kind":"picture","file":%q,"name":"Sea","dark":[%d,%d,%d],"light":[%d,%d,%d],"average":[%d,%d,%d]}}`,
		id+".png", dark, dark, dark, light, light, light, (dark+light)/2, (dark+light)/2, (dark+light)/2)
}

// iterm is a colour preset as iTerm2 exports it, cut to what Relay reads.
const iterm = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Background Color</key><dict><key>Alpha Component</key><real>1</real><key>Blue Component</key><real>0.8901960784</real><key>Color Space</key><string>sRGB</string><key>Green Component</key><real>0.9647058824</real><key>Red Component</key><real>0.9921568627</real></dict>
<key>Foreground Color</key><dict><key>Blue Component</key><real>0.6</real><key>Color Space</key><string>sRGB</string><key>Green Component</key><real>0.4</real><key>Red Component</key><real>0.2</real></dict>
</dict></plist>`
