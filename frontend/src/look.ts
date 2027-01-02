// How the window looks: its theme, and how much of the wallpaper behind it shows.
//
// Relay's own themes are colours in the stylesheets. A theme the person made is
// five colours, and the rest is worked out here so that nothing clashes. Over a
// wallpaper, every colour that has words in it is moved until it reads well.

// The five colours a person picks for a theme of their own.
export type Five = { base: string; side: string; text: string; accent: string; solid: string };
export type OwnTheme = Five & { id: string; name: string };

type RGB = [number, number, number];

// A wallpaper of the person's own. Go keeps the file and read its tone.
export type OwnWallpaper = { kind: "picture" | "gif" | "video"; file: string; name: string; dark: RGB; light: RGB; average: RGB };

export type Look = {
  // theme is one of Relay's, "match" for one made from the wallpaper, or the ID of one in themes.
  theme: string;
  themes: OwnTheme[];
  wallpaper: "ridges" | "own" | "none";
  own: OwnWallpaper | null;
  // show is how much of the wallpaper shows, and cards how clear the cards over it are, from 0 to 100.
  show: number;
  cards: number;
};

export const plainLook: Look = { theme: "midnight", themes: [], wallpaper: "ridges", own: null, show: 83, cards: 80 };

export const relayThemes = [
  { id: "midnight", name: "Midnight", light: false },
  { id: "graphite", name: "Graphite", light: false },
  { id: "paper", name: "Paper", light: true },
  { id: "harbour", name: "Harbour", light: true },
  { id: "clay", name: "Clay", light: true },
];

export const fiveNames: Record<keyof Five, string> = { base: "Background", side: "Sidebar", text: "Text", accent: "Accent", solid: "Buttons" };
const five = Object.keys(fiveNames) as (keyof Five)[];

// Everything a theme sets. Card surfaces follow from these in the stylesheets.
const tokens = ["side", "base", "tab", "soft", "bar", "text", "fg", "muted", "dim", "line", "line2", "brand", "solid", "on", "accent", "focus", "orange", "blue", "purple", "red", "green", "add", "del", "claude"] as const;
type Token = (typeof tokens)[number];
export type Colors = Record<Token, string> & { light: boolean };

// Quiet words lose their tint as they are made stronger. Colours that mean something keep it.
const quiet: Token[] = ["fg", "muted", "dim"];
const meaningful: Token[] = ["orange", "blue", "purple", "red", "green", "claude", "accent"];
const leans: Partial<Record<Token, number>> = { orange: 22, red: -22 };

// How dark and how light Ridges gets by night and by day.
const ridges = {
  night: { dark: [14, 20, 40] as RGB, light: [74, 77, 124] as RGB, average: [45, 52, 90] as RGB },
  day: { dark: [120, 153, 174] as RGB, light: [223, 232, 238] as RGB, average: [177, 197, 209] as RGB },
};

const hex = (c: number[]) => "#" + c.map((x) => Math.round(Math.max(0, Math.min(255, x))).toString(16).padStart(2, "0")).join("");
const rgb = (h: string): RGB => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16)) as RGB;
const mix = (a: string, b: string, t: number) => hex(rgb(a).map((x, i) => x * (1 - t) + rgb(b)[i]! * t));
const long = (h: string) => (h.length === 4 ? "#" + [...h.slice(1)].map((c) => c + c).join("") : h).toLowerCase();
const isHex = (h: unknown): h is string => typeof h === "string" && /^#[0-9a-f]{6}$/i.test(h);

function luminance(c: number[]): number {
  const [r, g, b] = c.map((x) => (x / 255 <= 0.04045 ? x / 255 / 12.92 : ((x / 255 + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
}

function contrast(a: number[], b: number[]): number {
  const [low, high] = [luminance(a), luminance(b)].sort((x, y) => x - y);
  return (high! + 0.05) / (low! + 0.05);
}

const isLight = (h: string) => luminance(rgb(h)) > 0.18;

// fit moves a colour towards white or black until it reads well on a ground.
function fit(color: string, ground: string, least: number): string {
  const end = isLight(ground) ? "#000000" : "#ffffff";
  let moved = color;
  for (let t = 0; t <= 1.001 && contrast(rgb(moved), rgb(ground)) < least; t += 0.05) moved = mix(color, end, Math.min(1, t));
  return moved;
}

function hsl([r, g, b]: RGB): [number, number, number] {
  const [x, y, z] = [r / 255, g / 255, b / 255];
  const high = Math.max(x, y, z), low = Math.min(x, y, z), d = high - low, l = (high + low) / 2;
  if (!d) return [0, 0, l];
  const h = high === x ? ((y - z) / d + 6) % 6 : high === y ? (z - x) / d + 2 : (x - y) / d + 4;
  return [h * 60, d / (1 - Math.abs(2 * l - 1)), l];
}

function fromHSL(h: number, s: number, l: number): string {
  const f = (n: number) => {
    const k = (n + h / 30) % 12;
    return 255 * (l - s * Math.min(l, 1 - l) * Math.max(-1, Math.min(k - 3, 9 - k, 1)));
  };
  return hex([f(0), f(8), f(4)]);
}

// lift does what fit does and keeps the hue, growing stronger as it goes, so
// that orange, red and green stay apart where only pale colours can be read.
// Pale orange and pale red are close, so each may also lean away from the other.
function lift(color: string, ground: string, least: number, lean = 0): string {
  const [h, s, l] = hsl(rgb(color));
  const end = isLight(ground) ? 0 : 1;
  let moved = color;
  for (let t = 0; t <= 1.001 && contrast(rgb(moved), rgb(ground)) < least; t += 0.02) moved = fromHSL((h + end * lean * Math.min(1, t * 2) + 360) % 360, s + (1 - s) * Math.min(1, t * 2), l + (end - l) * Math.min(1, t));
  return moved;
}

// relayColors reads one of Relay's themes from the stylesheets, where its colours live.
const read = new Map<string, Colors>();
function relayColors(id: string): Colors {
  const known = read.get(id);
  if (known) return known;
  const light = relayThemes.find((one) => one.id === id)?.light ?? false;
  const wanted = ["body", ...(light ? ["body.light"] : []), "body.theme-" + id];
  const found: Partial<Record<Token, string>> = {};
  const rules = [...document.styleSheets].flatMap((sheet) => [...sheet.cssRules]).filter((rule): rule is CSSStyleRule => rule instanceof CSSStyleRule);
  for (const selector of wanted) {
    for (const rule of rules) {
      if (rule.selectorText !== selector) continue;
      for (const token of tokens) {
        const value = rule.style.getPropertyValue("--" + token).trim();
        if (value) found[token] = long(value);
      }
    }
  }
  const colors = { ...found, light } as Colors;
  read.set(id, colors);
  return colors;
}

// derive works out a whole theme from five colours.
export function derive({ base, side, text, accent, solid }: Five): Colors {
  const light = isLight(base);
  const signs = relayColors(light ? "harbour" : "midnight");
  const soft = mix(base, text, light ? 0.06 : 0.075);
  const brand = light ? solid : mix(base, accent, 0.38);
  const colors = {
    light, base, side, text, solid, soft,
    tab: mix(base, text, light ? 0.03 : 0.04),
    bar: mix(base, text, light ? 0.12 : 0.17),
    line: mix(base, text, 0.12),
    line2: mix(base, text, 0.27),
    // The count beside Inbox is white.
    brand: contrast(rgb(brand), [255, 255, 255]) < 4.5 ? fit(brand, "#ffffff", 4.5) : brand,
    on: contrast(rgb(solid), [255, 255, 255]) > 4.5 ? "#ffffff" : "#111111",
    add: mix(base, signs.green, 0.16),
    del: mix(base, signs.red, 0.16),
    fg: fit(mix(text, base, 0.16), soft, 7),
    muted: fit(mix(text, base, 0.36), soft, 4.8),
    dim: fit(mix(text, base, 0.42), soft, 4.5),
    accent: fit(accent, soft, 4.5),
    focus: fit(accent, soft, 4.5),
  } as Colors;
  for (const token of ["orange", "blue", "purple", "red", "green", "claude"] as const) colors[token] = lift(signs[token], soft, 4.5);
  return colors;
}

type Tone = { dark: RGB; light: RGB; average: RGB };

function toneOf(look: Look, light: boolean): Tone | null {
  if (look.wallpaper === "none") return null;
  if (look.wallpaper === "own" && look.own) return look.own;
  return light ? ridges.day : ridges.night;
}

// matched is the five colours of a theme made from the wallpaper: light for a
// bright one and dark for a dark one, so that more of it can show.
function matched(look: Look): Five {
  const average = (toneOf(look, false) ?? ridges.night).average;
  const most = Math.max(...average, 1);
  const h = average.map((x) => x / most);
  if (luminance(average) > 0.22) {
    return { base: hex(h.map((x) => 236 + x * 17)), side: hex(h.map((x) => 216 + x * 24)), text: "#1c1c1b", accent: hex(h.map((x) => x ** 3 * 125)), solid: hex(h.map((x) => x ** 3 * 85)) };
  }
  return { base: hex(h.map((x) => 14 + x * 18)), side: hex(h.map((x) => 9 + x * 12)), text: "#f4f4f2", accent: hex(h.map((x) => 120 + x * 115)), solid: "#f4f4f2" };
}

// themeOf is the theme that is really shown. One that is gone, or that needs a
// wallpaper when there is none, gives way to Midnight.
export function themeOf(look: Look): string {
  if (look.theme === "match") return look.wallpaper === "none" ? "midnight" : "match";
  return relayThemes.some((one) => one.id === look.theme) || look.themes.some((one) => one.id === look.theme) ? look.theme : "midnight";
}

export function themeName(look: Look): string {
  const id = themeOf(look);
  if (id === "match") return "From wallpaper";
  return relayThemes.find((one) => one.id === id)?.name ?? look.themes.find((one) => one.id === id)?.name ?? "";
}

const colorsCache = new Map<string, Colors>();
const veilCache = new Map<string, Veil | null>();
const cacheLimit = 32;

function rememberCache<V>(cache: Map<string, V>, k: string, value: V): V {
  if (cache.size >= cacheLimit) cache.delete(cache.keys().next().value!);
  cache.set(k, value);
  return value;
}

export function colorsOf(look: Look, id = themeOf(look)): Colors {
  if (id === "match") {
    const tone = toneOf(look, false) ?? ridges.night;
    const k = "match:" + tone.average.join(",");
    return colorsCache.get(k) ?? rememberCache(colorsCache, k, derive(matched(look)));
  }
  const own = look.themes.find((one) => one.id === id);
  if (own) {
    const k = `own:${own.base}|${own.side}|${own.text}|${own.accent}|${own.solid}`;
    return colorsCache.get(k) ?? rememberCache(colorsCache, k, derive(own));
  }
  return relayColors(id);
}

// fiveOf is the five colours to start from when the person changes the theme shown.
export function fiveOf(look: Look): Five {
  const id = themeOf(look);
  const from = look.themes.find((one) => one.id === id) ?? (id === "match" ? matched(look) : relayColors(id));
  return Object.fromEntries(five.map((key) => [key, from[key]])) as Five;
}

const over = (c: number[], under: number[], share: number) => c.map((x, i) => x * share + under[i]! * (1 - share));

// Veil is what lies between the wallpaper and the words.
export type Veil = {
  // page is how solid the window's colour over the wallpaper is, and card how solid a card is.
  page: number;
  card: number;
  // moved holds the colours that had to change to be read over the wallpaper.
  moved: Partial<Record<Token, string>>;
};

const leastText = 5.5;
const leastQuiet = 4.6;

// veilOf finds the thinnest veil that leaves the words readable. It counts with
// the part of the wallpaper that is closest to the colour of the words.
export function veilOf(look: Look, colors: Colors): Veil | null {
  const tone = toneOf(look, colors.light);
  if (!tone) return null;
  const spot = colors.light ? tone.dark : tone.light;
  const k = `${spot.join(",")}|${look.show}|${look.cards}|${colors.light ? 1 : 0}|${colors.side}|${colors.base}|${colors.tab}|${colors.soft}|${colors.text}|${colors.fg}|${colors.muted}|${colors.dim}|${colors.accent}|${colors.orange}|${colors.blue}|${colors.purple}|${colors.red}|${colors.green}|${colors.claude}`;
  if (veilCache.has(k)) return veilCache.get(k)!;
  const card = 1 - look.cards / 100;
  // Every ground words can lie on: the sidebar, the page, a card, and a code block or a message.
  const grounds = (page: number) => {
    const side = over(rgb(colors.side), spot, page);
    const base = over(rgb(colors.base), side, page / 2);
    const tab = over(rgb(colors.tab), base, card);
    return [side, base, tab, over(rgb(colors.side), tab, card), over(rgb(colors.soft), base, card)];
  };
  const worst = (color: string, page: number) => Math.min(...grounds(page).map((ground) => contrast(rgb(color), ground)));
  let page = 1 - look.show / 100;
  // A theme that is itself hard to read gets no better than it is without a wallpaper.
  const least = Math.min(leastText, worst(colors.text, 1));
  while (page < 1 && worst(colors.text, page) < least) page = Math.min(1, page + 0.01);
  const moved: Veil["moved"] = {};
  const under = grounds(page).map(hex);
  for (const token of quiet) moved[token] = under.reduce((color, ground) => fit(color, ground, leastQuiet), colors[token]);
  for (const token of meaningful) moved[token] = under.reduce((color, ground) => lift(color, ground, leastQuiet, leans[token]), colors[token]);
  return rememberCache(veilCache, k, { page, card, moved });
}

// readable says whether the theme's own text stands out from its background.
export const readable = (colors: Colors) => Math.min(contrast(rgb(colors.text), rgb(colors.base)), contrast(rgb(colors.text), rgb(colors.side))) >= 4.5;

// dress puts the look on the page, where the stylesheets find it.
export function dress(look: Look): void {
  const body = document.body;
  const id = themeOf(look);
  const colors = colorsOf(look, id);
  const relays = relayThemes.some((one) => one.id === id);
  const veil = veilOf(look, colors);
  body.classList.toggle("light", colors.light);
  for (const one of relayThemes) body.classList.toggle("theme-" + one.id, one.id === id);
  body.classList.toggle("theme-own", !relays);
  body.classList.toggle("over", !!veil);
  for (const token of tokens) {
    const value = veil?.moved[token] ?? (relays ? undefined : colors[token]);
    if (value) body.style.setProperty("--" + token, value);
    else body.style.removeProperty("--" + token);
  }
  if (veil) {
    // The page adds half its veil again over the sidebar's, and the open session's card is never too thin to see.
    const veils = { page: veil.page, base: veil.page / 2, card: veil.card, open: Math.max(veil.card, 0.35) };
    for (const [name, share] of Object.entries(veils)) body.style.setProperty("--veil-" + name, (share * 100).toFixed(1) + "%");
  }
}

// rememberedLook keeps what can be trusted of a look saved earlier. Windows from
// before themes and wallpapers saved only the theme, by the same names.
export function rememberedLook(saved: Partial<Record<keyof Look, unknown>>): Look {
  const percent = (value: unknown, otherwise: number) => (typeof value === "number" && value >= 0 && value <= 100 ? value : otherwise);
  const themes = (Array.isArray(saved.themes) ? saved.themes : []).filter(
    (one): one is OwnTheme => !!one && typeof one.id === "string" && typeof one.name === "string" && five.every((key) => isHex(one[key])),
  );
  const own = savedWallpaper(saved.own);
  const look: Look = {
    theme: typeof saved.theme === "string" ? saved.theme : plainLook.theme,
    themes, own,
    wallpaper: saved.wallpaper === "none" || (saved.wallpaper === "own" && own) ? saved.wallpaper : "ridges",
    show: percent(saved.show, plainLook.show),
    cards: percent(saved.cards, plainLook.cards),
  };
  return { ...look, theme: themeOf(look) };
}

function savedWallpaper(value: unknown): OwnWallpaper | null {
  const one = value as OwnWallpaper | null;
  const tone = (c: unknown) => Array.isArray(c) && c.length === 3 && c.every((x) => typeof x === "number" && x >= 0 && x <= 255);
  return one && ["picture", "gif", "video"].includes(one.kind) && typeof one.file === "string" && typeof one.name === "string" && tone(one.dark) && tone(one.light) && tone(one.average) ? one : null;
}

// Themes as files.

const fileKeys: Record<keyof Five, string> = { base: "background", side: "sidebar", text: "text", accent: "accent", solid: "buttons" };

export function themeFile(theme: OwnTheme): string {
  return JSON.stringify({ relayTheme: 1, name: theme.name, ...Object.fromEntries(five.map((key) => [fileKeys[key], theme[key]])) }, null, 2) + "\n";
}

export const themeNameLimit = 40;

// readTheme reads a theme saved by Relay, a Ghostty theme or an iTerm2 colour
// preset. It throws what is wrong in words the person can use.
export function readTheme(text: string, name: string): Omit<OwnTheme, "id"> {
  const trimmed = text.trim();
  const called = (name.trim() || "My theme").slice(0, themeNameLimit);
  if (trimmed.startsWith("{")) return readRelay(trimmed, called);
  if (/^<\?xml|^<!DOCTYPE plist|^<plist/i.test(trimmed)) return { name: called, ...fromTerminal(readITerm(trimmed)) };
  return { name: called, ...fromTerminal(readGhostty(trimmed)) };
}

function readRelay(text: string, name: string): Omit<OwnTheme, "id"> {
  const wrong = new Error("That is not a theme saved by Relay.");
  let saved: Record<string, unknown>;
  try {
    saved = JSON.parse(text) as Record<string, unknown>;
  } catch {
    throw wrong;
  }
  if (saved.relayTheme !== 1 || !five.every((key) => isHex(saved[fileKeys[key]]))) throw wrong;
  const colors = Object.fromEntries(five.map((key) => [key, (saved[fileKeys[key]] as string).toLowerCase()])) as Five;
  return { name: (typeof saved.name === "string" && saved.name.trim() ? saved.name.trim() : name).slice(0, themeNameLimit), ...colors };
}

type Terminal = { background?: string; foreground?: string; cursor?: string; black?: string; blue?: string };

// A terminal has no sidebar or buttons, so those come from the colours nearest to them.
function fromTerminal({ background, foreground, cursor, black, blue }: Terminal): Five {
  if (!background || !foreground) throw new Error("That theme needs a background and a text colour. Relay reads its own themes, Ghostty themes and iTerm2 colour presets.");
  const near = black && isLight(black) === isLight(background) && contrast(rgb(black), rgb(background)) < 1.6;
  return {
    base: background,
    side: near ? black : isLight(background) ? mix(background, foreground, 0.06) : mix(background, "#000000", 0.2),
    text: foreground,
    accent: blue ?? cursor ?? foreground,
    solid: foreground,
  };
}

// Ghostty themes are lines such as "background = #1f2430" and "palette = 4=#73d0ff".
function readGhostty(text: string): Terminal {
  const color = (value: string) => (/^#?[0-9a-f]{6}$/i.test(value) ? "#" + value.replace("#", "").toLowerCase() : undefined);
  const found: Terminal = {};
  for (const line of text.split(/\r?\n/)) {
    const match = /^\s*([a-z-]+)\s*=\s*(.*?)\s*$/.exec(line);
    if (!match) continue;
    const [, key, raw] = match as unknown as [string, string, string];
    const value = raw.replace(/^"(.*)"$/, "$1");
    if (key === "background") found.background = color(value);
    if (key === "foreground") found.foreground = color(value);
    if (key === "cursor-color") found.cursor = color(value);
    if (key === "palette") {
      const entry = /^(\w+)\s*=\s*(.+)$/.exec(value);
      if (entry && Number(entry[1]) === 0) found.black = color(entry[2]!);
      if (entry && Number(entry[1]) === 4) found.blue = color(entry[2]!);
    }
  }
  return found;
}

// iTerm2 presets are property lists: a name such as "Ansi 4 Color", then its
// red, green and blue from 0 to 1. One made for both modes marks each name.
function readITerm(text: string): Terminal {
  if (!text.endsWith("</plist>")) throw new Error("That iTerm2 colour preset is damaged.");
  // Each colour is a dictionary with no other inside it, so it ends at the next closing tag.
  const all = new Map<string, Map<string, string>>();
  for (const part of text.split("</dict>")) {
    const at = part.lastIndexOf("<dict>");
    const before = part.slice(0, Math.max(at, 0)).trimEnd();
    if (!before.endsWith("</key>")) continue;
    const name = before.slice(before.lastIndexOf("<key>") + 5, -6);
    all.set(name, new Map([...part.slice(at).matchAll(/<key>([^<]*)<\/key>\s*<\w+>([^<]*)</g)].map((one) => [one[1]!, one[2]!])));
  }
  const color = (name: string) => {
    const parts = all.get(name) ?? all.get(name + " (Dark)");
    if (!parts) return undefined;
    const c = ["Red", "Green", "Blue"].map((part) => Number(parts.get(part + " Component") ?? NaN));
    if (!c.every((x) => x >= 0 && x <= 1)) return undefined;
    return parts.get("Color Space") === "P3" ? fromP3(c) : hex(c.map((x) => x * 255));
  };
  return { background: color("Background Color"), foreground: color("Foreground Color"), cursor: color("Cursor Color"), black: color("Ansi 0 Color"), blue: color("Ansi 4 Color") };
}

// fromP3 finds the nearest colour of the page's own range to a Display P3 one.
function fromP3(c: number[]): string {
  const [r, g, b] = c.map((x) => (x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4)) as RGB;
  const linear = [1.2249 * r - 0.2247 * g, -0.042 * r + 1.0419 * g, -0.0197 * r - 0.0786 * g + 1.0979 * b];
  return hex(linear.map((x) => 255 * (x <= 0.0031308 ? 12.92 * Math.max(0, x) : 1.055 * x ** (1 / 2.4) - 0.055)));
}
