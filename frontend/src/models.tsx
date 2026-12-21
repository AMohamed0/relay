// The models a provider's own tool says it offers, as every model picker
// shows them: its current versions first, then the older ones it still lists.
import type { Provider } from "../bindings/github.com/AMohamed0/relay/internal/desktop";

export function defaultModelLabel(provider: Provider): string {
  return provider.defaultModel ? "Default (" + provider.defaultModel + ")" : "Default model";
}

/** The options of a model <select>, with the provider's default first. */
export function ModelOptions({ provider }: { provider: Provider }) {
  const current = provider.models.filter((m) => !m.older);
  const older = provider.models.filter((m) => m.older);
  return (
    <>
      <option value="">{defaultModelLabel(provider)}</option>
      {current.map((m) => (
        <option key={m.id} value={m.id} title={m.exact}>
          {m.name}
        </option>
      ))}
      {older.length > 0 && (
        <optgroup label="Older versions">
          {older.map((m) => (
            <option key={m.id} value={m.id} title={m.exact}>
              {m.name}
            </option>
          ))}
        </optgroup>
      )}
    </>
  );
}

/** The same models as choices for the / command picker. */
export function modelChoices(provider: Provider, withDefault: boolean) {
  const all = [...provider.models.filter((m) => !m.older), ...provider.models.filter((m) => m.older)].map((m) => ({ id: m.id, label: m.older ? m.name + " (older)" : m.name }));
  return withDefault ? [{ id: "", label: defaultModelLabel(provider) }, ...all] : all;
}

/** The tool's own name for the model a session runs, such as "Fable 5.2". */
export function modelName(providers: Provider[], provider: string, model: string): string {
  const tool = providers.find((p) => p.id === provider);
  const named = tool?.models.find((m) => m.id === model || m.exact === model);
  if (named) return named.name;
  if (model) return model;
  return tool?.defaultModel || tool?.name || provider;
}
