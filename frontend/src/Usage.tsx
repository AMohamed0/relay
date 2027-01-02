// The Usage page: every provider's allowance, how it has moved, and each
// limit with its part in it. Go decides what each reading means and words
// it. Nothing here weighs a number.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { CSSProperties, KeyboardEvent, PointerEvent } from "react";
import { Usage as Backend } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { History, SessionSpending } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { Allowance, State } from "./state";
import { Wins } from "./Allowance";

// The two charts, named by the limit each one follows.
const periods = [
  { key: "5h", button: "5 hours", title: "5-hour window", none: "No readings in the last 5 hours.", note: "15 min intervals · Gaps mark resets" },
  { key: "week", button: "Week", title: "this week", none: "No readings in the last 7 days.", note: "Daily readings · Gaps mark resets" },
];

// How each line is told from the others: by colour and by its dashes. The
// first three are the design's, one for each provider. The rest are for a
// provider that keeps a limit for each of several model groups.
type Look = { color: string; dash: string; swatch: CSSProperties };
const looks: Look[] = [
  { color: "var(--text)", dash: "", swatch: { borderTopStyle: "solid" } },
  { color: "var(--blue)", dash: "11 5", swatch: { borderTopStyle: "dashed" } },
  { color: "var(--muted)", dash: "2 5", swatch: { borderTopStyle: "dotted" } },
  { color: "var(--purple)", dash: "9 4 2 4", swatch: { borderTop: 0, height: 2, background: "repeating-linear-gradient(90deg,currentColor 0 7px,transparent 7px 10px,currentColor 10px 12px,transparent 12px 15px)" } },
  { color: "var(--green)", dash: "5 3", swatch: { borderTop: 0, height: 2, background: "repeating-linear-gradient(90deg,currentColor 0 4px,transparent 4px 6px)" } },
];
const order = ["claude", "codex", "antigravity"];

// lookOf gives each line its own look: its provider's when that is free, the next spare one otherwise.
function lookOf(lines: History["lines"]): Look[] {
  const taken = new Set<number>();
  return lines.map((line) => {
    let pick = Math.max(order.indexOf(line.provider), 0);
    while (taken.has(pick) && taken.size < looks.length) pick = pick < 3 ? 3 : (pick + 1) % looks.length;
    taken.add(pick);
    return looks[pick];
  });
}

// The ring beside a provider's number, drawn as the design draws it.
function Ring({ percent, low }: { percent: number; low: boolean }) {
  const r = 22;
  const w = 5;
  const c = 2 * Math.PI * r;
  const box = (r + w) * 2;
  return (
    <svg className="arc" viewBox={`0 0 ${box} ${box}`} aria-hidden="true">
      <circle cx={box / 2} cy={box / 2} r={r} fill="none" stroke="var(--line2)" strokeWidth={w} />
      {percent > 0 && (
        <circle cx={box / 2} cy={box / 2} r={r} fill="none" stroke={low ? "var(--orange)" : "var(--fg)"} strokeWidth={w} strokeLinecap="round" strokeDasharray={`${(c * percent) / 100} ${c}`} />
      )}
    </svg>
  );
}

function Card({ one }: { one: Allowance }) {
  return (
    <section className={"card stat" + (one.tone ? " " + one.tone : "")}>
      <div>
        <h3>
          <Agent provider={one.provider} />
          {one.name}
          {one.known && <span className="chip">{one.blocked ? "Blocked" : one.label}</span>}
        </h3>
        {one.group && <small className="group">{one.group}</small>}
        {one.known ? (
          <div className="num">
            {one.left}
            <small>left</small>
          </div>
        ) : (
          <p className="why">{one.why}</p>
        )}
      </div>
      {one.known && <Ring percent={one.percent} low={one.tone === "low"} />}
      <Wins limits={one.limits} />
    </section>
  );
}

// The chart of what was left at each sample. It works as a slider: the
// pointer or the arrow keys pick a sample, and a note shows its readings.
function Chart({ history, period }: { history: History; period: number }) {
  const root = useRef<HTMLDivElement>(null);
  const plot = useRef<SVGSVGElement>(null);
  const tip = useRef<HTMLDivElement>(null);
  const rootLeft = useRef(0);
  const [size, setSize] = useState({ width: 0, height: 0 });
  const last = history.times.length - 1;
  const [picked, setPicked] = useState(last);
  const [shown, setShown] = useState(false);

  useLayoutEffect(() => {
    const measure = () => {
      if (!root.current || !plot.current) return;
      rootLeft.current = root.current.getBoundingClientRect().left;
      setSize({ width: root.current.clientWidth, height: plot.current.clientHeight });
    };
    measure();
    const watch = new ResizeObserver(measure);
    watch.observe(root.current!);
    return () => watch.disconnect();
  }, []);

  const index = Math.max(0, Math.min(picked, last));
  const { width, height } = size;
  const left = 40;
  const right = width - 12;
  const x = (i: number) => left + ((right - left) * i) / last;
  const y = (value: number) => 10 + (height - 38) * (1 - value / 100);

  // The note sits beside the picked sample, on the side with more room, moved via GPU transform.
  useLayoutEffect(() => {
    if (!shown || !tip.current) return;
    const offset = x(index) + (index > last / 2 ? -tip.current.offsetWidth - 14 : 14);
    tip.current.style.transform = `translate3d(${Math.round(offset)}px, 0, 0)`;
  }, [shown, index, width, last]);

  const select = (i: number, show = true) => {
    setPicked(Math.max(0, Math.min(i, last)));
    setShown(show);
  };
  const onEnter = () => {
    if (root.current) rootLeft.current = root.current.getBoundingClientRect().left;
  };
  const onMove = (event: PointerEvent) => select(Math.round(((event.clientX - rootLeft.current - left) * last) / (right - left)));
  const onKey = (event: KeyboardEvent) => {
    const steps: Record<string, number | undefined> = { ArrowRight: index + 1, ArrowUp: index + 1, ArrowDown: index - 1, ArrowLeft: index - 1, Home: 0, End: last };
    const next = steps[event.key];
    if (next != null) {
      event.preventDefault();
      select(next);
    }
    if (event.key === "Escape") select(last, false);
  };

  const lines = history.lines;
  const look = useMemo(() => lookOf(lines), [lines]);
  const amount = (n: number, i: number) => lines[n].points[i].left;
  const said = (n: number, i: number) => (amount(n, i) == null ? "no reading" : amount(n, i) + "%");
  const dots = (i: number) =>
    lines.map((line, n) => {
      const value = amount(n, i);
      return value == null ? null : <circle key={line.name} cx={x(i)} cy={y(value)} r="4" fill="var(--base)" stroke={look[n].color} strokeWidth="1.6" />;
    });

  // Static backdrop, axes, and series paths only recompute when data or chart dimensions change.
  const staticPlot = useMemo(() => {
    if (width <= 0) return null;
    const xAt = (i: number) => left + ((right - left) * i) / last;
    const yAt = (value: number) => 10 + (height - 38) * (1 - value / 100);
    return (
      <>
        <rect x={left} y={yAt(10)} width={right - left} height={yAt(0) - yAt(10)} fill="var(--orange)" opacity=".05" />
        {[100, 75, 50, 25, 10, 0].map((n) => (
          <g key={n}>
            <text x="0" y={yAt(n) + 3.5} className={n === 10 ? "limit" : undefined}>
              {n}%
            </text>
            <path d={`M${left} ${yAt(n)}H${right}`} stroke={n === 10 ? "var(--orange)" : "var(--line)"} strokeDasharray={n === 10 ? "4 5" : n ? "3 5" : undefined} opacity={n === 10 ? ".62" : undefined} />
          </g>
        ))}
        {history.times.map((time, i) =>
          !period && i % 4 ? null : (
            <text key={i} x={xAt(i)} y={height - 6} textAnchor={i === 0 ? "start" : i === last ? "end" : "middle"}>
              {time}
            </text>
          ),
        )}
        {lines.map((line, n) => {
          // A line starts afresh after a gap in the readings and after a reset, and each fresh start is marked.
          let path = "";
          const starts: number[] = [];
          line.points.forEach((point, i) => {
            if (point.left == null) return;
            const fresh = point.opens || i === 0 || line.points[i - 1].left == null;
            if (fresh && i > 0) starts.push(i);
            path += (fresh ? "M" : "L") + xAt(i) + " " + yAt(point.left) + " ";
          });
          return (
            <g key={line.name}>
              {starts.map((i) => (
                <circle key={i} cx={xAt(i)} cy={yAt(line.points[i].left!)} r="3.2" stroke={look[n].color} fill="var(--base)" strokeWidth="1.6" />
              ))}
              <path d={path} fill="none" stroke={look[n].color} strokeWidth={n ? 1.7 : 2.1} strokeLinejoin="round" strokeLinecap="round" strokeDasharray={look[n].dash || undefined} />
            </g>
          );
        })}
        {lines.map((line, n) => {
          const value = line.points[last].left;
          return value == null ? null : <circle key={line.name} cx={xAt(last)} cy={yAt(value)} r="4" fill="var(--base)" stroke={look[n].color} strokeWidth="1.6" />;
        })}
      </>
    );
  }, [history, lines, look, period, width, height, left, right, last]);

  return (
    <div
      className="plotwrap"
      id="timeline"
      ref={root}
      tabIndex={0}
      role="slider"
      aria-label="Allowance history. Use arrow keys to inspect readings."
      aria-valuemin={0}
      aria-valuemax={last}
      aria-valuenow={index}
      aria-valuetext={[history.times[index], ...lines.map((line, n) => line.name + " " + said(n, index))].join(", ")}
      onPointerEnter={onEnter}
      onPointerMove={onMove}
      onPointerLeave={() => select(last, false)}
      onFocus={() => select(index)}
      onBlur={() => select(last, false)}
      onKeyDown={onKey}
    >
      <svg className="plot" ref={plot} aria-hidden="true">
        {staticPlot}
        {width > 0 && (
          <g id="cursor">
            {shown && (
              <>
                <path d={`M${x(index)} 10V${y(0)}`} stroke="var(--line2)" />
                {dots(index)}
              </>
            )}
          </g>
        )}
      </svg>
      <div className="tip" ref={tip} style={{ left: 0 }} hidden={!shown}>
        <b>{history.times[index]}</b>
        {lines.map((line, n) => (
          <div className="between" key={line.name}>
            <span>{line.name}</span>
            <b>{said(n, index)}</b>
          </div>
        ))}
      </div>
    </div>
  );
}

export function Usage({ s }: { s: State }) {
  const [period, setPeriod] = useState(0);
  const [history, setHistory] = useState<History | null>(null);
  const [problem, setProblem] = useState("");
  const chosen = periods[period];

  // The chart is asked for again whenever the limits change, which Go says at least once a minute.
  useEffect(() => {
    let current = true;
    Backend.History(chosen.key).then(
      (answer) => {
        if (current) {
          setHistory(answer);
          setProblem("");
        }
      },
      (error) => current && setProblem(message(error)),
    );
    return () => {
      current = false;
    };
  }, [chosen.key, s.usage]);

  // What each session used this week, read again as often as the limits are.
  const [week, setWeek] = useState<SessionSpending[] | null>(null);
  useEffect(() => {
    let current = true;
    Backend.Spending().then(
      (answer) => current && setWeek(answer),
      () => current && setWeek([]),
    );
    return () => {
      current = false;
    };
  }, [s.usage]);

  const drawn = history?.lines.some((line) => line.points.some((point) => point.left != null)) ?? false;
  const look = history ? lookOf(history.lines) : [];
  return (
    <main>
      <div className="page">
        <div className="pagehead">
          <h1>
            Usage <span>{chosen.title}</span>
          </h1>
          <span className="gap" />
          <div className="seg" role="group" aria-label="Chart period">
            {periods.map((one, i) => (
              <button type="button" key={one.key} aria-pressed={i === period} onClick={() => setPeriod(i)}>
                {one.button}
              </button>
            ))}
          </div>
        </div>
        {s.usage.length === 0 ? (
          <p role="status">Relay has not loaded any limits yet.</p>
        ) : (
          <div className="stats">
            {s.usage.map((one) => (
              <Card key={one.provider + "/" + one.group} one={one} />
            ))}
          </div>
        )}
        <section className="card chart">
          <div className="between">
            <h3>
              Allowance <span>remaining</span>
            </h3>
            <small>{history?.updated}</small>
          </div>
          {problem ? (
            <p className="none" role="alert">
              {problem}
            </p>
          ) : history && drawn ? (
            <>
              <Chart key={chosen.key} history={history} period={period} />
              <div className="legend">
                {history.lines.map((line, n) => {
                  const end = line.points.filter((point) => point.left != null).at(-1);
                  return (
                    <span key={line.name}>
                      <i style={{ color: look[n].color, ...look[n].swatch }} />
                      {line.name} · {end ? end.left + "%" : "no reading"}
                    </span>
                  );
                })}
                <small>
                  <Icon name="clock" />
                  {chosen.note}
                </small>
              </div>
            </>
          ) : (
            <p className="none">{history ? chosen.none : "Reading the history."}</p>
          )}
        </section>
        {s.usage.length > 0 && (
          <table className="rows">
            <thead>
              <tr>
                <th>Provider</th>
                <th>Limit</th>
                <th>Left</th>
                <th>Resets in</th>
                <th>Source</th>
                <th>Role</th>
              </tr>
            </thead>
            <tbody>
              {s.usage.flatMap((one, at) => {
                const first = at === 0 || s.usage[at - 1].provider !== one.provider;
                const name = (
                  <td>
                    <span>
                      {first && <Agent provider={one.provider} />}
                      {first && one.name}
                    </span>
                  </td>
                );
                // A limit for every model also applies to each group, and is listed once.
                const own = one.limits.filter((limit) => limit.group === one.group);
                if (one.limits.length === 0) {
                  return [
                    <tr key={one.provider}>
                      {name}
                      <td colSpan={5} className="none">
                        {one.why}
                      </td>
                    </tr>,
                  ];
                }
                return own.map((limit, i) => (
                  <tr key={one.provider + "/" + limit.group + "/" + limit.key}>
                    {i === 0 ? name : <td />}
                    <td className="mono">{limit.title}</td>
                    <td className={"mono" + (limit.tone === "hit" ? " red" : limit.tone === "low" ? " amber" : "")}>{limit.left}</td>
                    <td className="mono">{limit.reset}</td>
                    <td className="mono">
                      {limit.source} · {limit.read}
                    </td>
                    <td>{limit.role && <span className={"role" + (limit.tone === "hit" ? " block" : limit.role === "In charge" ? "" : " hold")}>{limit.role}</span>}</td>
                  </tr>
                ));
              })}
            </tbody>
          </table>
        )}
        <p className="muted" style={{ fontSize: 13, marginTop: 14 }}>The limit with the least left is in charge · A limit at 0% blocks its provider · Stale, expired and count-only readings are never acted on</p>
        <section className="card spending">
          <div className="between">
            <h3>
              Sessions <span>this week</span>
            </h3>
            <small>API prices · ≈ estimated from token counts · Ranges reflect unknown cache use</small>
          </div>
          {week === null ? (
            <p className="none">Reading what each session used.</p>
          ) : week.length === 0 ? (
            <p className="none">No turns in the last 7 days said what they used.</p>
          ) : (
            <table className="rows">
              <thead>
                <tr>
                  <th>Session</th>
                  <th>Tokens</th>
                  <th>Turns</th>
                  <th>Cost</th>
                </tr>
              </thead>
              <tbody>
                {week.map((one) => {
                  const open = s.sessions.find((n) => n.id === one.session);
                  return (
                    <tr key={one.session}>
                      <td>
                        <span>
                          <Agent provider={one.provider} />
                          {open ? (
                            <button type="button" className="link" onClick={() => actions.pick(open)}>
                              {one.title}
                            </button>
                          ) : (
                            one.title
                          )}
                        </span>
                      </td>
                      <td className="mono">{one.spent.tokens}</td>
                      <td className="mono">{one.spent.turns}</td>
                      <td className="mono">{one.spent.cost || "Unavailable"}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </section>
      </div>
    </main>
  );
}
