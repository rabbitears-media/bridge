import { type FormEvent, useEffect, useEffectEvent, useId, useRef, useState } from "react";
import { ApiError, call, messageOf } from "./api.ts";
import type { Host } from "./host.ts";
import type { components } from "./schema.gen.ts";
import { Card, ErrorLine, Field } from "./ui.tsx";

type Kind = components["schemas"]["ManagerKind"];
type Manager = components["schemas"]["Manager"];
type Probe = components["schemas"]["Probe"];

const KINDS: Record<Kind, { name: string; what: string; example: string }> = {
  radarr: { name: "Radarr", what: "movies", example: "http://radarr:7878" },
  sonarr: { name: "Sonarr", what: "shows", example: "http://sonarr:8989" },
};

const free = (bytes: number) => {
  const tb = bytes / 1e12;
  return tb >= 1 ? `${Number(tb.toFixed(1))} TB` : `${Math.round(bytes / 1e9)} GB`;
};

/** Keeps the choice when the options still hold it, else takes the first option. A set-up
 * manager's choice is never replaced: it shows as lost until the admin picks another. */
const keep = (choice: string, options: string[]) =>
  options.includes(choice) ? choice : (options[0] ?? "");

/** One media manager's settings, as the admin's cards show them. */
export function ManagerCard({
  host,
  kind,
  stored,
  onChanged,
}: {
  host: Host;
  kind: Kind;
  stored?: Manager;
  onChanged: () => void;
}) {
  const { name, what, example } = KINDS[kind];
  const errId = useId();
  const [url, setUrl] = useState(stored?.url ?? "");
  const [apiKey, setApiKey] = useState("");
  const [profile, setProfile] = useState(stored ? String(stored.qualityProfileId) : "");
  const [folder, setFolder] = useState(stored?.rootFolder ?? "");
  const [probe, setProbe] = useState<Probe>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  // Set while Save or Remove is in flight: nothing may change under it.
  const [locked, setLocked] = useState(false);
  const [asking, setAsking] = useState(false);
  // Counts probes started and edits made, so an answer for an old address is dropped.
  const generation = useRef(0);

  async function run(work: () => Promise<void>, lock = false) {
    setBusy(true);
    setLocked(lock);
    setError(undefined);
    try {
      await work();
    } catch (x) {
      setError(messageOf(x));
    } finally {
      setBusy(false);
      setLocked(false);
    }
  }

  /** The probe's answer, or undefined when an edit or a newer probe overtook it. */
  const fetchProbe = async () => {
    const mine = ++generation.current;
    const body = { url: url.trim(), ...(apiKey.trim() && { apiKey: apiKey.trim() }) };
    try {
      const found = await call<Probe>(host, `/managers/${kind}/probe`, { method: "POST", body });
      return mine === generation.current ? found : undefined;
    } catch (x) {
      if (mine === generation.current) throw x;
    }
  };
  const edited = () => {
    generation.current++;
    setProbe(undefined);
  };
  const accept = (found: Probe) => {
    if (!stored) {
      setProfile((p) =>
        keep(
          p,
          found.qualityProfiles.map((q) => String(q.id)),
        ),
      );
      setFolder((f) =>
        keep(
          f,
          found.rootFolders.map((r) => r.path),
        ),
      );
    }
    setProbe(found);
  };
  const test = () =>
    run(async () => {
      setProbe(undefined);
      const found = await fetchProbe();
      if (found) accept(found);
    });
  const probeStored = useEffectEvent(() =>
    fetchProbe().then(
      (found) => found && accept(found),
      (x) => setError(messageOf(x)),
    ),
  );
  useEffect(() => {
    if (stored) void probeStored();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, as the card appears
  }, []);

  const save = (e: FormEvent) => {
    e.preventDefault();
    return run(async () => {
      const body = {
        url: url.trim(),
        ...(apiKey.trim() && { apiKey: apiKey.trim() }),
        qualityProfileId: Number(profile),
        rootFolder: folder,
      };
      await call<Manager>(host, `/managers/${kind}`, { method: "PUT", body });
      setApiKey("");
      onChanged();
    }, true);
  };

  const remove = () =>
    run(async () => {
      edited();
      await call<void>(host, `/managers/${kind}`, { method: "DELETE" }).catch((x) => {
        if (!(x instanceof ApiError && x.status === 404)) throw x; // already gone
      });
      setAsking(false);
      setUrl("");
      setApiKey("");
      setProfile("");
      setFolder("");
      setProbe(undefined);
      onChanged();
    }, true);

  const choices = !!probe;
  const profileOk = !!probe?.qualityProfiles.some((q) => String(q.id) === profile);
  const folderOk = !!probe?.rootFolders.some((r) => r.path === folder);
  const lost = [
    ...(choices && profile && !profileOk ? [profile] : []),
    ...(choices && folder && !folderOk ? [folder] : []),
  ]
    .map((v) => `${v} no longer exists in ${name}; choose another.`)
    .join(" ");
  const shown = error ?? (lost || undefined);
  return (
    <Card
      title={`${name} — ${what}`}
      tag={
        stored ? <span className="tag ok">Set up</span> : <span className="tag">Not set up</span>
      }
    >
      <form className="stack narrow" onSubmit={save}>
        <Field label="URL">
          <input
            className="in"
            type="text"
            placeholder={stored ? undefined : example}
            value={url}
            disabled={locked}
            onChange={(e) => (setUrl(e.currentTarget.value), edited())}
            aria-invalid={error ? true : undefined}
            aria-describedby={shown ? errId : undefined}
          />
        </Field>
        <Field label="API key">
          <input
            className="in"
            type="password"
            autoComplete="off"
            placeholder={stored ? "Saved; enter a new key to replace it" : "API key"}
            value={apiKey}
            disabled={locked}
            onChange={(e) => (setApiKey(e.currentTarget.value), edited())}
          />
        </Field>
        <Field
          label="Quality profile"
          hint={choices ? undefined : "Test the connection to load these"}
        >
          <select
            className="in"
            disabled={!choices || locked}
            value={profileOk ? profile : ""}
            onChange={(e) => setProfile(e.currentTarget.value)}
          >
            {choices && !profileOk ? (
              <option value="" disabled>
                Choose…
              </option>
            ) : null}
            {probe ? (
              probe.qualityProfiles.map((q) => (
                <option key={q.id} value={q.id}>
                  {q.name}
                </option>
              ))
            ) : (
              <option value="">Select a profile</option>
            )}
          </select>
        </Field>
        <Field label="Root folder" hint={choices ? undefined : "Test the connection to load these"}>
          <select
            className="in"
            disabled={!choices || locked}
            value={folderOk ? folder : ""}
            onChange={(e) => setFolder(e.currentTarget.value)}
          >
            {choices && !folderOk ? (
              <option value="" disabled>
                Choose…
              </option>
            ) : null}
            {probe ? (
              probe.rootFolders.map((r) => (
                <option key={r.path} value={r.path}>
                  {r.path} ({free(r.freeSpace)} free)
                </option>
              ))
            ) : (
              <option value="">Select a folder</option>
            )}
          </select>
        </Field>
        {probe ? (
          <p className="sub">
            {name} {probe.version} answered
          </p>
        ) : null}
        {shown ? (
          <div id={errId}>
            <ErrorLine message={shown} />
          </div>
        ) : (
          <ErrorLine />
        )}
        <div className="row">
          <button type="button" className="ib" disabled={busy} onClick={test}>
            Test
          </button>
          <button type="submit" className="ib p" disabled={busy || !profileOk || !folderOk}>
            Save
          </button>
          {stored && !asking ? (
            <button
              type="button"
              className="ib danger"
              disabled={locked}
              onClick={() => setAsking(true)}
            >
              Remove
            </button>
          ) : null}
          {stored && asking ? (
            <span className="confirm">
              <span className="sub">
                Remove {name}? Requests for {what} will fail until it is set up again.
              </span>
              <button type="button" className="ib danger" disabled={busy} onClick={remove}>
                Remove
              </button>
              <button
                type="button"
                className="ib"
                disabled={locked}
                onClick={() => setAsking(false)}
              >
                Cancel
              </button>
            </span>
          ) : null}
        </div>
      </form>
    </Card>
  );
}
