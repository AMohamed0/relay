// The hidden page of the typed event proof. Everything it reads from Go, it
// reads through the generated types, and the compiler checks those reads.
import { Events } from "@wailsio/runtime";
import { ProofReady, ProofSeen, RelaySessionChanged } from "../bindings/events";
import { Session, Sessions } from "../bindings/github.com/AMohamed0/relay/internal/desktop";

Events.On(RelaySessionChanged, (event) => {
  const session = event.data;
  // The next two lines must not compile. If the event's data were untyped
  // they would, and the build would fail on an unused @ts-expect-error.
  // @ts-expect-error a session has no such field
  session.nope;
  // @ts-expect-error live is a boolean
  const wrong: string = session.live;
  void wrong;

  // Field by field, so the echo is what TypeScript read and not the object passed through.
  const read = new Session({
    id: session.id,
    terminal: session.terminal,
    live: session.live,
    status: session.status,
    kind: session.kind,
    message: session.message,
    reason: session.reason,
    exitCode: session.exitCode,
    signal: session.signal,
  });
  void Events.Emit(ProofSeen, read);
});

const sessions: Session[] = await Sessions.List();
void Events.Emit(ProofReady, sessions.length);
