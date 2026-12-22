// The theme and the wallpaper: the sidebar's quick menu, and the part of
// Settings where both are chosen and changed.
import { useEffect, useRef, useState } from "react";
import type { CSSProperties, KeyboardEvent } from "react";
import { Appearance } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import { colorsOf, fiveNames, fiveOf, readTheme, readable, relayThemes, themeFile, themeName, themeNameLimit, themeOf, veilOf } from "./look";
import type { Five, Look, OwnTheme, OwnWallpaper } from "./look";
import { actions, message } from "./state";
import type { State } from "./state";

// choices lists every theme that can be picked now.
function choices(look: Look): { id: string; name: string }[] {
  return [...relayThemes, ...(look.wallpaper === "none" ? [] : [{ id: "match", name: "From wallpaper" }]), ...look.themes];
}

function Swatch({ look, id }: { look: Look; id: string }) {
  const colors = colorsOf(look, id);
  const paint = (color: string): CSSProperties => ({ background: color });
  return (
    <span className="swatch" style={paint(colors.base)} aria-hidden="true">
      <i style={paint(colors.side)} />
      <b style={paint(colors.accent)} />
    </span>
  );
}

// ThemeMenu is the button at the foot of the sidebar. It names the theme and lists the others.
export function ThemeMenu({ s, settings }: { s: State; settings: () => void }) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const current = themeOf(s);

  function close() {
    setOpen(false);
    button.current?.focus();
  }
  useEffect(() => {
    if (!open) return;
    menu.current?.querySelector<HTMLElement>("[aria-checked=true]")?.focus();
    const away = (event: MouseEvent) => {
      const target = event.target as Node;
      if (!menu.current?.contains(target) && !button.current?.contains(target)) setOpen(false);
    };
    window.addEventListener("mousedown", away);
    return () => window.removeEventListener("mousedown", away);
  }, [open]);

  function move(event: KeyboardEvent) {
    const items = [...menu.current!.querySelectorAll<HTMLElement>("button")];
    const at = items.indexOf(document.activeElement as HTMLElement);
    const to = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: items.length - 1 }[event.key];
    if (to !== undefined) items[(to + items.length) % items.length]!.focus();
    else if (event.key === "Escape") close();
    else {
      // Tab leaves the menu, and leaves it closed.
      if (event.key === "Tab") setOpen(false);
      return;
    }
    event.preventDefault();
    event.stopPropagation();
  }
  return (
    <>
      <button ref={button} type="button" className="appearance" aria-label="Switch theme" title="Switch theme" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name={colorsOf(s).light ? "sun" : "moon"} />
        <span>{themeName(s)}</span>
        <Icon name="switch" />
      </button>
      {open && (
        <div ref={menu} className="thememenu" role="menu" aria-label="Theme" onKeyDown={move}>
          {choices(s).map(({ id, name }) => (
            <button key={id} type="button" role="menuitemradio" aria-checked={id === current} tabIndex={-1} onClick={() => { actions.look({ theme: id }); close(); }}>
              <Swatch look={s} id={id} />
              <span>{name}</span>
              {id === current && <Icon name="check" />}
            </button>
          ))}
          <hr />
          <button type="button" role="menuitem" tabIndex={-1} onClick={() => { setOpen(false); settings(); }}>
            Themes and wallpaper…
          </button>
        </div>
      )}
    </>
  );
}

// ColorField takes a colour from the Mac's picker or as it is written on the web.
function ColorField({ label, value, change }: { label: string; value: string; change: (value: string) => void }) {
  const [typed, setTyped] = useState<string | null>(null);
  function type(text: string) {
    setTyped(text);
    const found = /^#?([0-9a-f]{6})$/i.exec(text.trim());
    if (found) change("#" + found[1]!.toLowerCase());
  }
  return (
    <label>
      <input type="color" aria-label={label + " colour"} value={value} onChange={(e) => { setTyped(null); change(e.target.value); }} />
      <span>{label}</span>
      <input type="text" aria-label={label + " colour code"} spellCheck={false} maxLength={7} value={typed ?? value} onChange={(e) => type(e.target.value)} onBlur={() => setTyped(null)} />
    </label>
  );
}

const newID = () => "own-" + crypto.randomUUID();

// LookSettings changes the window as the person tries things. Settings keeps
// the result on Save and puts the old look back on Cancel.
export function LookSettings({ s }: { s: State }) {
  const [problem, setProblem] = useState("");
  const [said, setSaid] = useState("");
  const [paste, setPaste] = useState<string | null>(null);
  const [copying, setCopying] = useState(false);
  const theme = themeOf(s);
  const mine = s.themes.find((one) => one.id === theme);
  const colors = colorsOf(s);
  const veil = veilOf(s, colors);
  const shown = veil ? Math.round((1 - veil.page) * 100) : 0;

  function clear() {
    setProblem("");
    setSaid("");
  }
  function pick(change: Partial<Look>) {
    clear();
    actions.look(change);
  }
  function add(made: Omit<OwnTheme, "id">) {
    const id = newID();
    pick({ themes: [...s.themes, { ...made, id }], theme: id });
  }
  // A change to one of Relay's themes becomes a theme of the person's own.
  function recolor(change: Partial<Five>) {
    if (mine) pick({ themes: s.themes.map((one) => (one.id === mine.id ? { ...one, ...change } : one)) });
    else add({ name: "My theme", ...fiveOf(s), ...change });
  }
  function rename(name: string) {
    pick({ themes: s.themes.map((one) => (one.id === theme ? { ...one, name } : one)) });
  }
  function read(text: string, name: string) {
    try {
      add(readTheme(text, name));
      setPaste(null);
    } catch (error) {
      setProblem(message(error));
    }
  }
  async function openTheme() {
    clear();
    try {
      const file = await Appearance.OpenTheme();
      if (file.text) read(file.text, file.name);
    } catch (error) {
      setProblem(message(error));
    }
  }
  async function saveTheme() {
    clear();
    const five = mine ?? { id: "", name: themeName(s), ...fiveOf(s) };
    try {
      if (await Appearance.SaveTheme(five.name, themeFile(five))) setSaid("Theme saved.");
    } catch (error) {
      setProblem(message(error));
    }
  }
  async function choose() {
    clear();
    setCopying(true);
    try {
      const chosen = await Appearance.ChooseWallpaper();
      if (chosen.file) actions.look({ wallpaper: "own", own: chosen as unknown as OwnWallpaper });
    } catch (error) {
      setProblem(message(error));
    } finally {
      setCopying(false);
    }
  }
  return (
    <section className="looks">
      <h3>Theme</h3>
      <fieldset>
        <legend>Theme</legend>
        {choices(s).map(({ id, name }) => (
          <label key={id} title={name}>
            <input type="radio" name="theme" checked={id === theme} onChange={() => pick({ theme: id })} />
            <Swatch look={s} id={id} />
            <span>{name}</span>
          </label>
        ))}
      </fieldset>
      {mine && (
        <label>
          Name
          <input type="text" maxLength={themeNameLimit} value={mine.name} onChange={(e) => rename(e.target.value)} />
        </label>
      )}
      <div className="fives" role="group" aria-label="Theme colours">
        {(Object.keys(fiveNames) as (keyof Five)[]).map((key) => (
          <ColorField key={theme + key} label={fiveNames[key]} value={mine?.[key] ?? fiveOf(s)[key]} change={(value) => recolor({ [key]: value })} />
        ))}
      </div>
      {!readable(colors) && <p className="problem" role="status">This text is hard to read on this background.</p>}
      <div className="flex">
        <button type="button" className="line" onClick={() => void openTheme()}>Import theme…</button>
        <button type="button" className="line" aria-expanded={paste !== null} onClick={() => setPaste(paste === null ? "" : null)}>Paste a theme</button>
        <button type="button" className="line" onClick={() => void saveTheme()}>Export…</button>
        {mine && <button type="button" className="deny" onClick={() => pick({ themes: s.themes.filter((one) => one.id !== mine.id), theme: "midnight" })}>Delete theme</button>}
        {said && <small role="status">{said}</small>}
      </div>
      {paste !== null && (
        <>
          <label>
            A Ghostty theme or an iTerm2 colour preset
            <textarea spellCheck={false} value={paste} onChange={(e) => setPaste(e.target.value)} />
          </label>
          <div className="flex">
            <button type="button" className="line" disabled={!paste.trim()} onClick={() => { clear(); read(paste, ""); }}>Use this theme</button>
          </div>
        </>
      )}

      <h3 className="next">Wallpaper</h3>
      <fieldset>
        <legend>Wallpaper</legend>
        <label>
          <input type="radio" name="wallpaper" checked={s.wallpaper === "ridges"} onChange={() => pick({ wallpaper: "ridges" })} />
          <span>Ridges</span>
        </label>
        {s.own && (
          <label title={s.own.name}>
            <input type="radio" name="wallpaper" checked={s.wallpaper === "own"} onChange={() => pick({ wallpaper: "own" })} />
            <span>{s.own.name}</span>
          </label>
        )}
        <label>
          <input type="radio" name="wallpaper" checked={s.wallpaper === "none"} onChange={() => pick({ wallpaper: "none", theme: theme === "match" ? "midnight" : theme })} />
          <span>None</span>
        </label>
      </fieldset>
      <div className="flex">
        <button type="button" className="line" disabled={copying} onClick={() => void choose()}>{copying ? "Copying…" : "Choose a picture, GIF or video…"}</button>
      </div>
      {s.wallpaper !== "none" && (
        <>
          <label>
            How much it shows
            <input type="range" min={0} max={100} value={s.show} onChange={(e) => pick({ show: Number(e.target.value) })} />
          </label>
          {shown < s.show && <small role="status">Held at {shown}% so the words stay readable.</small>}
          <label>
            How clear the cards are
            <input type="range" min={0} max={100} value={s.cards} onChange={(e) => pick({ cards: Number(e.target.value) })} />
          </label>
        </>
      )}
      {problem && <p className="problem" role="alert">{problem}</p>}
    </section>
  );
}
