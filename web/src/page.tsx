import { useEffect, useEffectEvent, useState } from "react";
import { call, messageOf } from "./api.ts";
import type { Host } from "./host.ts";
import type { components } from "./schema.gen.ts";
import { ManagerCard } from "./manager-card.tsx";
import { StatusCard } from "./status-card.tsx";
import { ErrorLine } from "./ui.tsx";

type Status = components["schemas"]["Status"];
type Manager = components["schemas"]["Manager"];

const KINDS = ["radarr", "sonarr"] as const;

const STATUS_EVERY_MS = 30_000;

/** The one page of the bridge's admin: connection status, then a card per media manager. */
export function Page({ host }: { host: Host }) {
  const [status, setStatus] = useState<Status>();
  const [managers, setManagers] = useState<Manager[]>();
  const [error, setError] = useState<string>();
  const loadStatus = () =>
    call<Status>(host, "/status").then(
      (s) => (setStatus(s), setError(undefined)),
      (x) => setError(messageOf(x)),
    );
  const loadManagers = () =>
    call<Manager[]>(host, "/managers").then(setManagers, (x) => setError(messageOf(x)));
  const changed = () => void Promise.all([loadManagers(), loadStatus()]);
  const poll = useEffectEvent(() => void loadStatus());
  const start = useEffectEvent(() => void loadManagers());
  useEffect(() => {
    start();
    poll();
    const timer = setInterval(poll, STATUS_EVERY_MS);
    return () => clearInterval(timer);
  }, []);
  return (
    <>
      <div className="head">
        <h1>Media managers</h1>
        <span className="sub">Radarr and Sonarr, used for requests</span>
      </div>
      {error ? <ErrorLine message={error} /> : null}
      {status ? <StatusCard status={status} /> : null}
      {managers
        ? KINDS.map((kind) => (
            <ManagerCard
              key={kind}
              host={host}
              kind={kind}
              stored={managers.find((m) => m.kind === kind)}
              onChanged={changed}
            />
          ))
        : null}
    </>
  );
}
