import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { fakeHost } from "./fake-host.ts";
import "./main.tsx";
import type { BridgeElement } from "./main.tsx";

const bridge = () =>
  fakeHost({
    "GET /status": {
      body: { version: "dev", registered: true, needsUpdate: false, requestsOff: false },
    },
    "GET /managers": { body: [] },
    "POST /managers/sonarr/probe": {
      body: { version: "4.0.9", qualityProfiles: [], rootFolders: [] },
    },
  });

test("re-ext-bridge renders into its light DOM, follows a new host, and unmounts when removed", async () => {
  const el = document.createElement("re-ext-bridge") as BridgeElement;
  await act(async () => {
    document.body.append(el);
  });
  expect(el.shadowRoot).toBeNull();
  expect(el.textContent).toBe("");

  const first = bridge();
  await act(async () => {
    el.host = first.host;
  });
  expect(el.querySelectorAll("h1")).toHaveLength(1);
  expect(screen.getByText("Connected to Rabbit Ears")).toBeTruthy();

  const second = bridge();
  await act(async () => {
    el.host = second.host;
  });
  expect(el.querySelectorAll("h1")).toHaveLength(1);
  await userEvent.click(screen.getAllByRole("button", { name: "Test" })[1]);
  expect(second.calls.some((c) => c.path === "/managers/sonarr/probe")).toBe(true);
  expect(first.calls.some((c) => c.path === "/managers/sonarr/probe")).toBe(false);

  await act(async () => {
    el.remove();
  });
  expect(el.textContent).toBe("");
});
