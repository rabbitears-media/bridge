import type { components } from "./schema.gen.ts";

type Status = components["schemas"]["Status"];

const UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ["day", 86_400],
  ["hour", 3_600],
  ["minute", 60],
];
const rtf = new Intl.RelativeTimeFormat("en", { numeric: "auto" });

function ago(iso: string, now = Date.now()) {
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  const [unit, size] = UNITS.find(([, size]) => s >= size) ?? ["second", 1];
  return s < 60 ? "just now" : rtf.format(-Math.floor(s / size), unit);
}

/** Whether the bridge reaches Rabbit Ears, as a line or two above the managers. */
export function StatusCard({ status }: { status: Status }) {
  if (!status.registered) {
    return (
      <div className="card">
        <p className="sub">
          Not registered. Add this bridge under Extensions in the Rabbit Ears admin.
        </p>
      </div>
    );
  }
  const lines = [];
  if (status.needsUpdate) {
    lines.push(
      <div className="card" key="update">
        <p className="err" role="alert">
          This bridge asks for permissions not yet approved. Update it on the{" "}
          <a href="/admin/extensions">Extensions</a> page.
        </p>
      </div>,
    );
  }
  if (status.requestsOff) {
    lines.push(
      <div className="card" key="off">
        <p className="sub">Requests are off in Rabbit Ears; nothing to send.</p>
      </div>,
    );
  }
  if (status.lastError) {
    lines.push(
      <div className="card" key="error">
        <p className="warn">
          Last check failed: {status.lastError}. The bridge retries every 5 minutes.
        </p>
      </div>,
    );
  }
  if (lines.length) return lines;
  return (
    <div className="card">
      <div className="row">
        <span className="dot"></span>
        <span>Connected to Rabbit Ears</span>
        <span className="sub">
          · {status.lastSyncAt ? `last checked ${ago(status.lastSyncAt)}` : "not checked yet"}
        </span>
      </div>
    </div>
  );
}
