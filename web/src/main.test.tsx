import { act, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import "./main.tsx";
import type { BridgeElement, Host } from "./main.tsx";

test("re-ext-bridge renders into itself and unmounts when removed", async () => {
  const el = document.createElement("re-ext-bridge") as BridgeElement;
  await act(async () => {
    document.body.append(el);
  });
  expect(screen.getByText(/Media managers/)).toBeTruthy();
  const host: Host = { version: 1, fetch: () => Promise.reject(), path: "managers", navigate() {} };
  await act(async () => {
    el.host = host;
  });
  expect(el.textContent).toBe("Media managers");
  await act(async () => {
    el.remove();
  });
  expect(el.textContent).toBe("");
});
