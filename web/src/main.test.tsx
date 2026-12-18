import { act, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { fakeHost } from "./fake-host.ts";
import "./main.tsx";
import type { BridgeElement } from "./main.tsx";

const status = (version: string) => ({
  "GET /status": { body: { version, registered: true, needsUpdate: false, requestsOff: false } },
  "GET /managers": { body: [] },
});

test("re-ext-bridge renders into its light DOM, follows a new host, and unmounts when removed", async () => {
  const el = document.createElement("re-ext-bridge") as BridgeElement;
  await act(async () => {
    document.body.append(el);
  });
  expect(el.shadowRoot).toBeNull();
  expect(el.textContent).toBe("");

  const first = fakeHost(status("1"));
  await act(async () => {
    el.host = first.host;
  });
  expect(el.querySelector("h1")?.textContent).toBe("Media managers");
  expect(screen.getByText("Connected to Rabbit Ears")).toBeTruthy();
  expect(first.calls.length).toBeGreaterThan(0);

  const second = fakeHost(status("2"));
  await act(async () => {
    el.host = second.host;
  });
  expect(el.querySelectorAll("h1")).toHaveLength(1);
  await act(async () => {
    el.host = { ...second.host, path: "other" };
  });
  expect(el.querySelector("h1")).toBeTruthy();

  await act(async () => {
    el.remove();
  });
  expect(el.textContent).toBe("");
});
