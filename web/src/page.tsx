import { useEffect, useEffectEvent, useState } from "react";
import { call, messageOf } from "./api.ts";
import type { Host } from "./host.ts";
import type { components } from "./schema.gen.ts";
import { StatusCard } from "./status-card.tsx";
import { ErrorLine } from "./ui.tsx";

type Status = components["schemas"]["Status"];

const STATUS_EVERY_MS = 30_000;

/** The one page of the bridge's admin: connection status, then a card per media manager. */
export function Page({ host }: { host: Host }) {
  const [status, setStatus] = useState<Status>();
  const [error, setError] = useState<string>();
  const loadStatus = useEffectEvent(() =>
    call<Status>(host, "/status").then(
      (s) => (setStatus(s), setError(undefined)),
      (x) => setError(messageOf(x)),
    ),
  );
  useEffect(() => {
    void loadStatus();
    const timer = setInterval(() => void loadStatus(), STATUS_EVERY_MS);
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
    </>
  );
}
