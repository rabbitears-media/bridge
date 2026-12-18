import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { fakeHost } from "./fake-host.ts";
import { Page } from "./page.tsx";
import type { components } from "./schema.gen.ts";

type Status = components["schemas"]["Status"];

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const status = (over: Partial<Status> = {}): Status => ({
  version: "dev",
  registered: true,
  serverUrl: "http://re",
  needsUpdate: false,
  requestsOff: false,
  ...over,
});

async function show(s: Status) {
  const { host, calls } = fakeHost({ "GET /status": { body: s } });
  await act(async () => {
    render(<Page host={host} />);
  });
  return calls;
}

beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true }));
afterEach(() => vi.useRealTimers());

test("connected shows the relative time of the last check", async () => {
  await show(status({ lastSyncAt: ago(2 * 60_000 + 5_000) }));
  expect(screen.getByText("Connected to Rabbit Ears")).toBeTruthy();
  expect(screen.getByText("· last checked 2 minutes ago")).toBeTruthy();
});

test("connected before any check says so", async () => {
  await show(status());
  expect(screen.getByText("Connected to Rabbit Ears")).toBeTruthy();
  expect(screen.getByText("· not checked yet")).toBeTruthy();
});

test("a failed check is a warning", async () => {
  await show(status({ lastError: "Radarr answered 503" }));
  const line = screen.getByText(
    "Last check failed: Radarr answered 503. The bridge retries every 5 minutes.",
  );
  expect(line.className).toBe("warn");
});

test("needing an update is an error linking to Extensions", async () => {
  await show(status({ needsUpdate: true }));
  const link = screen.getByRole("link", { name: "Extensions" });
  expect(link.getAttribute("href")).toBe("/admin/extensions");
  expect(link.closest("p")!.className).toBe("err");
  expect(link.closest("p")!.getAttribute("role")).toBe("alert");
  expect(link.closest("p")!.textContent).toBe(
    "This bridge asks for permissions not yet approved. Update it on the Extensions page.",
  );
});

test("requests off is a muted line", async () => {
  await show(status({ requestsOff: true }));
  expect(screen.getByText("Requests are off in Rabbit Ears; nothing to send.").className).toBe(
    "sub",
  );
  expect(screen.queryByText("Connected to Rabbit Ears")).toBeNull();
});

test("not registered is a muted line", async () => {
  await show(status({ registered: false }));
  const line = screen.getByText(/Not registered/);
  expect(line.className).toBe("sub");
  expect(screen.queryByText("Connected to Rabbit Ears")).toBeNull();
});

test("status is fetched again every 30 seconds", async () => {
  const calls = await show(status());
  expect(calls.filter((c) => c.path === "/status")).toHaveLength(1);
  await act(async () => {
    await vi.advanceTimersByTimeAsync(30_000);
  });
  expect(calls.filter((c) => c.path === "/status")).toHaveLength(2);
});

test("a failed status fetch is shown", async () => {
  const { host } = fakeHost({
    "GET /status": { status: 500, body: { code: "internal", message: "boom" } },
    "GET /managers": { body: [] },
  });
  await act(async () => {
    render(<Page host={host} />);
  });
  expect(screen.getByRole("alert").textContent).toBe("boom");
});
