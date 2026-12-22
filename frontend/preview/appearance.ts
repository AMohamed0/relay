// The part macOS plays in the real window: it draws the wallpaper behind the
// page. Here Ridges is one still picture, and a file is taken as an address.
type View = { kind: string; file: string; day: boolean };

const night = ["#39406b", "#e8b98f", "#4a4d7c", "#3a4170", "#2c355f", "#20294d", "#161d3a", "#0e1428"];
const day = ["#dfe8ee", "#f3c9a0", "#c9d8e0", "#b7cbd6", "#a6bdcb", "#95b0c1", "#86a4b7", "#7899ae"];

// These are the hills of internal/wallpaper/show_darwin.go.
function ridges(light: boolean): string {
  const [sky, sun, ...hills] = light ? day : night;
  const wave = (x: number, length: number, phase: number) => Math.sin((2 * Math.PI * Math.max(1, Math.round(2880 / (2 * Math.PI * length))) * x) / 2880 + phase);
  const paths = hills.map((color, k) => {
    let d = "M0 900";
    for (let x = 0; x <= 1440; x += 6) d += `L${x} ${(250 + k * 108 + wave(x, 210 - k * 14, k * 2) * (46 - k * 3) + wave(x, 67, k) * 13 + wave(x, 29, k * 5) * 4).toFixed(1)}`;
    return `<path fill="${color}" d="${d}L1440 900Z"/>`;
  });
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMid slice"><path fill="${sky}" d="M0 0h1440v900H0z"/><circle cx="1090" cy="250" r="74" fill="${sun}"/>${paths.join("")}</svg>`;
  return `url("data:image/svg+xml,${encodeURIComponent(svg)}")`;
}

export const Appearance = {
  async ShowWallpaper(view: View) {
    const image = view.kind === "none" ? "" : view.kind === "ridges" ? ridges(view.day) : `url("${view.file}")`;
    document.documentElement.style.background = image && image + " center/cover fixed";
  },
  async ChooseWallpaper() { return { kind: "", file: "", name: "" }; },
  async KeepWallpaper(_file: string) {},
  async OpenTheme() { return { name: "", text: "" }; },
  async SaveTheme(_name: string, _text: string) { return true; },
};
