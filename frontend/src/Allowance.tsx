// The Allowance card at the foot of the inspector: what is left of the
// subscription a session runs on. Go decides what each reading means and
// words it. Nothing here weighs a number.
import { Icon } from "./icons";
import { actions } from "./state";
import type { Allowance as Standing, Session, State } from "./state";

type Limit = Standing["limits"][number];

// Wins draws a provider's limits as rows: name, meter, amount and time to reset.
export function Wins({ limits }: { limits: Limit[] }) {
  if (limits.length === 0) return null;
  return (
    <div className="wins">
      {limits.map((limit) => (
        // A reading that cannot be acted on is drawn dim, like a limit on hold, and never in a warning colour.
        <div className={"wrow" + (limit.tone === "off" ? " hold off" : limit.tone ? " " + limit.tone : "")} key={limit.group + "/" + limit.key}>
          {/* An amount that is not a percentage has no meter, and its name takes the room. */}
          <span title={limit.title} className={limit.meter ? undefined : "wide"}>
            {limit.label}
          </span>
          {limit.meter && (
            <div className="meter">
              <i style={{ width: limit.fill + "%" }} />
            </div>
          )}
          <b>{limit.left}</b>
          <small>{limit.note}</small>
        </div>
      ))}
    </div>
  );
}

// inCharge is the allowance a session's model runs on. It is nothing when the provider meters its
// model groups apart and Relay does not know which one the model belongs to.
export function inCharge(s: State, session: Session): Standing | undefined {
  const mine = s.usage.filter((one) => one.provider === session.provider);
  // The limits kept for the session's own model group count with the ones
  // for every model. A model with no group of its own has only those.
  return mine.find((one) => one.group === session.group) ?? mine.find((one) => one.group === "") ?? (mine.length === 1 ? mine[0] : undefined);
}

export function Allowance({ s, session }: { s: State; session: Session }) {
  const mine = s.usage.filter((one) => one.provider === session.provider);
  if (mine.length === 0) return null;
  const details = (
    <button type="button" className="tiny" onClick={() => actions.show("usage")}>
      Details <Icon name="right" />
    </button>
  );
  const one = inCharge(s, session);
  if (!one) {
    // Relay knows the session's provider but not which model group its model
    // belongs to, so no single limit can be named as the one in charge.
    return (
      <section className="card stat quota">
        <div className="between">
          <h3>Allowance</h3>
          <span className="chip">{mine.length} model groups</span>
        </div>
        <p className="why">{mine[0].name} meters each model group apart. Relay cannot tell which one this session uses.</p>
        {mine.map((one) => (
          <div className="grouped" key={one.group}>
            <h4>
              {one.group || "Every model"}
              <span>{one.known ? one.left + " left" : "No current reading"}</span>
            </h4>
            <Wins limits={one.limits} />
          </div>
        ))}
        <div className="between">
          <small>{mine.find((one) => one.read)?.read}</small>
          {details}
        </div>
      </section>
    );
  }
  return (
    <section className={"card stat quota" + (one.tone ? " " + one.tone : "")}>
      <div className="between">
        <h3>Allowance</h3>
        {one.known && <span className="chip">{one.limit}</span>}
      </div>
      {one.known && (
        <div className="num">
          {one.left}
          <small>left</small>
        </div>
      )}
      <p className="why">{one.why}</p>
      <Wins limits={one.limits} />
      <div className="between">
        <small>{one.read}</small>
        {details}
      </div>
    </section>
  );
}
