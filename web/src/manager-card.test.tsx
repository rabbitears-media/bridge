import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { fakeHost } from "./fake-host.ts";
import { Page } from "./page.tsx";
import type { components } from "./schema.gen.ts";

type Manager = components["schemas"]["Manager"];
type Probe = components["schemas"]["Probe"];

const probe = (version: string): Probe => ({
  version,
  qualityProfiles: [
    { id: 1, name: "Any" },
    { id: 2, name: "HD-1080p" },
  ],
  rootFolders: [
    { path: "/media/a", freeSpace: 1.2e12 },
    { path: "/media/b", freeSpace: 340e9 },
  ],
});

const radarr: Manager = {
  kind: "radarr",
  url: "http://radarr:7878",
  qualityProfileId: 2,
  rootFolder: "/media/b",
  createdAt: "2026-01-01T00:00:00Z",
  modifiedAt: "2026-01-01T00:00:00Z",
};

/** A bridge holding `managers`, whose PUT and DELETE change what GET /managers answers. */
function bridge(managers: Manager[], routes: Parameters<typeof fakeHost>[0] = {}) {
  const held = [...managers];
  return fakeHost({
    "GET /status": {
      body: { version: "dev", registered: true, needsUpdate: false, requestsOff: false },
    },
    "GET /managers": () => ({ body: held }),
    "POST /managers/radarr/probe": { body: probe("5.14.0") },
    "POST /managers/sonarr/probe": { body: probe("4.0.9") },
    "PUT /managers/radarr": (b) => {
      held.splice(0, held.length, { ...radarr, ...(b as object) });
      return { body: held[0] };
    },
    "PUT /managers/sonarr": (b) => {
      held.push({ ...radarr, ...(b as object), kind: "sonarr" });
      return { status: 201, body: held.at(-1) };
    },
    "DELETE /managers/radarr": () => (held.splice(0, held.length), { status: 204 }),
    ...routes,
  });
}

async function show(fake: ReturnType<typeof bridge>) {
  await act(async () => {
    render(<Page host={fake.host} />);
  });
  return {
    radarr: within(screen.getByRole("region", { name: "Radarr — movies" })),
    sonarr: within(screen.getByRole("region", { name: "Sonarr — shows" })),
  };
}

const sent = (fake: ReturnType<typeof bridge>, method: string, path: string) =>
  fake.calls.filter((c) => c.method === method && c.path === path);

test("a set-up manager probes with its stored key and preselects its choices", async () => {
  const fake = bridge([radarr]);
  const { radarr: card } = await show(fake);
  expect(sent(fake, "POST", "/managers/radarr/probe").map((c) => c.body)).toEqual([
    { url: "http://radarr:7878" },
  ]);
  expect(card.getByText("Set up")).toBeTruthy();
  expect(card.getByLabelText("URL")).toHaveProperty("value", "http://radarr:7878");
  expect(card.getByLabelText("API key")).toHaveProperty(
    "placeholder",
    "Saved; enter a new key to replace it",
  );
  expect(card.getByLabelText("Quality profile")).toHaveProperty("value", "2");
  expect(card.getByLabelText("Root folder")).toHaveProperty("value", "/media/b");
  expect(card.getByRole("option", { name: "/media/a (1.2 TB free)" })).toBeTruthy();
  expect(card.getByRole("option", { name: "/media/b (340 GB free)" })).toBeTruthy();
  expect(card.getByText("Radarr 5.14.0 answered")).toBeTruthy();
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", false);
  expect(card.queryByText("Test the connection to load these")).toBeNull();
});

test("a manager not set up waits for a Test before offering choices", async () => {
  const fake = bridge([radarr]);
  const { sonarr: card } = await show(fake);
  expect(sent(fake, "POST", "/managers/sonarr/probe")).toHaveLength(0);
  expect(card.getByText("Not set up")).toBeTruthy();
  expect(card.getByLabelText("API key")).toHaveProperty("placeholder", "API key");
  expect(card.getByLabelText("Quality profile")).toHaveProperty("disabled", true);
  expect(card.getByLabelText("Root folder")).toHaveProperty("disabled", true);
  expect(card.getAllByText("Test the connection to load these")).toHaveLength(2);
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);
  expect(card.queryByRole("button", { name: "Remove" })).toBeNull();

  const user = userEvent.setup();
  await user.type(card.getByLabelText("URL"), "http://sonarr:8989");
  await user.type(card.getByLabelText("API key"), "k3y");
  await user.click(card.getByRole("button", { name: "Test" }));

  expect(sent(fake, "POST", "/managers/sonarr/probe").map((c) => c.body)).toEqual([
    { url: "http://sonarr:8989", apiKey: "k3y" },
  ]);
  expect(card.getByText("Sonarr 4.0.9 answered")).toBeTruthy();
  expect(card.getByLabelText("Quality profile")).toHaveProperty("disabled", false);
  expect(card.getByLabelText("Quality profile")).toHaveProperty("value", "1");
  expect(card.getByRole("option", { name: "HD-1080p" })).toBeTruthy();
  expect(card.getByLabelText("Root folder")).toHaveProperty("value", "/media/a");
  expect(card.queryByText("Test the connection to load these")).toBeNull();
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", false);
});

test("Save leaves the key out when none was typed", async () => {
  const fake = bridge([radarr]);
  const { radarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.selectOptions(card.getByLabelText("Quality profile"), "1");
  await user.selectOptions(card.getByLabelText("Root folder"), "/media/a");
  await user.click(card.getByRole("button", { name: "Save" }));
  const [put] = sent(fake, "PUT", "/managers/radarr");
  expect(put.body).toStrictEqual({
    url: "http://radarr:7878",
    qualityProfileId: 1,
    rootFolder: "/media/a",
  });
});

test("Save sends the key that was typed, then forgets it", async () => {
  const fake = bridge([radarr]);
  const { radarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.type(card.getByLabelText("API key"), "new-key");
  await user.click(card.getByRole("button", { name: "Test" }));
  await user.click(card.getByRole("button", { name: "Save" }));
  const [put] = sent(fake, "PUT", "/managers/radarr");
  expect(put.body).toStrictEqual({
    url: "http://radarr:7878",
    apiKey: "new-key",
    qualityProfileId: 2,
    rootFolder: "/media/b",
  });
  expect(card.getByLabelText("API key")).toHaveProperty("value", "");
});

test.each([
  ["URL", "/x"],
  ["API key", "x"],
])("editing the %s after a Test requires a new Test", async (label, typed) => {
  const fake = bridge([radarr]);
  const { radarr: card } = await show(fake);
  expect(card.getByText("Radarr 5.14.0 answered")).toBeTruthy();
  const user = userEvent.setup();
  await user.type(card.getByLabelText(label), typed);
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);
  expect(card.getByLabelText("Quality profile")).toHaveProperty("disabled", true);
  expect(card.getByLabelText("Root folder")).toHaveProperty("disabled", true);
  expect(card.getAllByText("Test the connection to load these")).toHaveLength(2);
  expect(card.queryByText(/answered/)).toBeNull();
  await user.click(card.getByRole("button", { name: "Test" }));
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", false);
});

test.each([
  ["succeeds", undefined],
  ["fails", { status: 502, body: { code: "manager_unreachable", message: "refused" } }],
])("a Test that %s after the URL changed is ignored", async (_, reply) => {
  const fake = bridge([radarr], reply ? { "POST /managers/sonarr/probe": reply } : {});
  let release!: () => void;
  const gate = new Promise<void>((resolve) => (release = resolve));
  const fetch = fake.host.fetch;
  fake.host.fetch = async (path, init) => {
    if (init?.method === "POST" && path === "/managers/sonarr/probe") await gate;
    return fetch(path, init);
  };
  const { sonarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.type(card.getByLabelText("URL"), "http://sonarr:8989");
  await user.type(card.getByLabelText("API key"), "k3y");
  await user.click(card.getByRole("button", { name: "Test" }));
  await user.type(card.getByLabelText("URL"), "/other");
  await act(async () => release());
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);
  expect(card.getByLabelText("Quality profile")).toHaveProperty("disabled", true);
  expect(card.queryByText(/answered/)).toBeNull();
  expect(card.queryByText("refused")).toBeNull();
});

test("saving a new manager sets it up", async () => {
  const fake = bridge([radarr]);
  const { sonarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.type(card.getByLabelText("URL"), "http://sonarr:8989");
  await user.type(card.getByLabelText("API key"), "k3y");
  await user.click(card.getByRole("button", { name: "Test" }));
  await user.click(card.getByRole("button", { name: "Save" }));
  expect(sent(fake, "PUT", "/managers/sonarr")[0].body).toStrictEqual({
    url: "http://sonarr:8989",
    apiKey: "k3y",
    qualityProfileId: 1,
    rootFolder: "/media/a",
  });
  expect(card.getByText("Set up")).toBeTruthy();
  expect(card.getByRole("button", { name: "Remove" })).toBeTruthy();
});

test("a failed Test shows the server's message and keeps the choices closed", async () => {
  const fake = bridge([radarr], {
    "POST /managers/sonarr/probe": {
      status: 502,
      body: {
        code: "manager_unreachable",
        message: "Sonarr did not answer at http://sonarr:8989: connection refused",
      },
    },
  });
  const { sonarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.type(card.getByLabelText("URL"), "http://sonarr:8989");
  await user.type(card.getByLabelText("API key"), "k3y");
  await user.click(card.getByRole("button", { name: "Test" }));
  expect(card.getByRole("alert").textContent).toBe(
    "Sonarr did not answer at http://sonarr:8989: connection refused",
  );
  expect(card.getByLabelText("URL").getAttribute("aria-invalid")).toBe("true");
  expect(card.getByLabelText("Quality profile")).toHaveProperty("disabled", true);
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);
  expect(card.queryByText(/answered/)).toBeNull();
});

test("a refused Save shows the server's message", async () => {
  const fake = bridge([radarr], {
    "PUT /managers/radarr": {
      status: 400,
      body: { code: "bad_request", message: "url must be http or https" },
    },
  });
  const { radarr: card } = await show(fake);
  await userEvent.setup().click(card.getByRole("button", { name: "Save" }));
  expect(card.getByRole("alert").textContent).toBe("url must be http or https");
});

test("Remove asks first, and only then deletes", async () => {
  const fake = bridge([radarr]);
  const { radarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.click(card.getByRole("button", { name: "Remove" }));
  expect(
    card.getByText("Remove Radarr? Requests for movies will fail until it is set up again."),
  ).toBeTruthy();
  expect(sent(fake, "DELETE", "/managers/radarr")).toHaveLength(0);

  await user.click(card.getByRole("button", { name: "Cancel" }));
  expect(card.queryByText(/Remove Radarr\?/)).toBeNull();
  expect(sent(fake, "DELETE", "/managers/radarr")).toHaveLength(0);

  await user.click(card.getByRole("button", { name: "Remove" }));
  await user.click(card.getByRole("button", { name: "Remove" }));
  expect(sent(fake, "DELETE", "/managers/radarr")).toHaveLength(1);
  expect(card.getByText("Not set up")).toBeTruthy();
  expect(card.queryByRole("button", { name: "Remove" })).toBeNull();
  expect(card.getByLabelText("URL")).toHaveProperty("value", "");
  expect(card.getByLabelText("Quality profile")).toHaveProperty("disabled", true);
});

test("Remove names the manager's kind", async () => {
  const fake = bridge([{ ...radarr, kind: "sonarr" }]);
  const { sonarr: card } = await show(fake);
  await userEvent.setup().click(card.getByRole("button", { name: "Remove" }));
  expect(
    card.getByText("Remove Sonarr? Requests for shows will fail until it is set up again."),
  ).toBeTruthy();
});

afterEach(() => vi.useRealTimers());

test("a failed managers load stays visible past a good status and is retried every 30 s", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  let down = true;
  const fake = bridge([radarr], {
    "GET /managers": () =>
      down ? { status: 500, body: { message: "managers down" } } : { body: [radarr] },
  });
  await act(async () => {
    render(<Page host={fake.host} />);
  });
  expect(screen.getByText("Connected to Rabbit Ears")).toBeTruthy();
  expect(screen.getByRole("alert").textContent).toBe("managers down");
  expect(screen.queryByRole("region", { name: "Radarr — movies" })).toBeNull();

  await act(async () => vi.advanceTimersByTimeAsync(30_000));
  expect(sent(fake, "GET", "/managers")).toHaveLength(2);
  expect(screen.getByRole("alert").textContent).toBe("managers down");

  down = false;
  await act(async () => vi.advanceTimersByTimeAsync(30_000));
  expect(sent(fake, "GET", "/managers")).toHaveLength(3);
  expect(screen.queryByText("managers down")).toBeNull();
  expect(screen.getByRole("region", { name: "Radarr — movies" })).toBeTruthy();

  await act(async () => vi.advanceTimersByTimeAsync(30_000));
  expect(sent(fake, "GET", "/managers")).toHaveLength(3);
});

test("a manager reload that answers after a newer one is ignored", async () => {
  let release!: () => void;
  const gate = new Promise<void>((resolve) => (release = resolve));
  let loads = 0;
  const fake = bridge([radarr], {
    "GET /managers": () => ({ body: loads === 2 ? [] : [radarr] }),
  });
  const fetch = fake.host.fetch;
  fake.host.fetch = async (path, init) => {
    if (path !== "/managers" || init?.method) return fetch(path, init);
    const n = loads++;
    const res = await fetch(path, init);
    if (n === 1) await gate;
    return res;
  };
  const { radarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.click(card.getByRole("button", { name: "Save" }));
  await user.click(card.getByRole("button", { name: "Save" }));
  expect(loads).toBe(3);
  await act(async () => release());
  expect(card.getByText("Set up")).toBeTruthy();
});

test("a stored choice the manager no longer has is not replaced; Save waits for a new one", async () => {
  const gone: Probe = {
    version: "5.14.0",
    qualityProfiles: [{ id: 1, name: "Any" }],
    rootFolders: [{ path: "/media/a", freeSpace: 1.2e12 }],
  };
  const fake = bridge([radarr], { "POST /managers/radarr/probe": { body: gone } });
  const { radarr: card } = await show(fake);
  const profile = card.getByLabelText("Quality profile");
  const folder = card.getByLabelText("Root folder");
  expect(profile).toHaveProperty("value", "");
  expect(folder).toHaveProperty("value", "");
  expect(card.getAllByRole("option", { name: "Choose…" })).toHaveLength(2);
  expect(card.getByRole("alert").textContent).toBe(
    "2 no longer exists in Radarr; choose another. /media/b no longer exists in Radarr; choose another.",
  );
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);

  const user = userEvent.setup();
  await user.click(card.getByRole("button", { name: "Test" }));
  expect(profile).toHaveProperty("value", "");
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);

  await user.selectOptions(profile, "1");
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);
  await user.selectOptions(folder, "/media/a");
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", false);
  expect(card.queryByRole("option", { name: "Choose…" })).toBeNull();
  expect(card.queryByRole("alert")).toBeNull();
  await user.click(card.getByRole("button", { name: "Save" }));
  expect(sent(fake, "PUT", "/managers/radarr")[0].body).toStrictEqual({
    url: "http://radarr:7878",
    qualityProfileId: 1,
    rootFolder: "/media/a",
  });
});

test("Remove cancels an on-load probe still in flight", async () => {
  let release!: () => void;
  const gate = new Promise<void>((resolve) => (release = resolve));
  const fake = bridge([radarr]);
  const fetch = fake.host.fetch;
  fake.host.fetch = async (path, init) => {
    const res = await fetch(path, init);
    if (init?.method === "POST" && path === "/managers/radarr/probe") await gate;
    return res;
  };
  const { radarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.click(card.getByRole("button", { name: "Remove" }));
  await user.click(card.getByRole("button", { name: "Remove" }));
  expect(card.getByText("Not set up")).toBeTruthy();
  await act(async () => release());
  expect(card.queryByText(/answered/)).toBeNull();
  expect(card.getByLabelText("Quality profile")).toHaveProperty("disabled", true);
  expect(card.getByLabelText("Quality profile")).toHaveProperty("value", "");
  expect(card.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true);
});

test("Remove treats a 404 as removed", async () => {
  const held = [radarr];
  const fake = bridge(held, {
    "DELETE /managers/radarr": () => (
      held.splice(0),
      { status: 404, body: { code: "not_found", message: "no such manager" } }
    ),
    "GET /managers": () => ({ body: held }),
  });
  const { radarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.click(card.getByRole("button", { name: "Remove" }));
  await user.click(card.getByRole("button", { name: "Remove" }));
  expect(card.getByText("Not set up")).toBeTruthy();
  expect(card.queryByRole("button", { name: "Remove" })).toBeNull();
  expect(card.queryByText("no such manager")).toBeNull();
});

test("Remove still shows any other failure", async () => {
  const fake = bridge([radarr], {
    "DELETE /managers/radarr": { status: 500, body: { code: "internal", message: "disk full" } },
  });
  const { radarr: card } = await show(fake);
  const user = userEvent.setup();
  await user.click(card.getByRole("button", { name: "Remove" }));
  await user.click(card.getByRole("button", { name: "Remove" }));
  expect(card.getByRole("alert").textContent).toBe("disk full");
  expect(card.getByText("Set up")).toBeTruthy();
});

test.each(["Save", "Remove"])(
  "the card's controls are locked while %s is in flight",
  async (what) => {
    let release!: () => void;
    const gate = new Promise<void>((resolve) => (release = resolve));
    const fake = bridge([radarr]);
    const fetch = fake.host.fetch;
    fake.host.fetch = async (path, init) => {
      if (init?.method === "PUT" || init?.method === "DELETE") await gate;
      return fetch(path, init);
    };
    const { radarr: card } = await show(fake);
    const user = userEvent.setup();
    if (what === "Remove") await user.click(card.getByRole("button", { name: "Remove" }));
    await user.click(card.getByRole("button", { name: what }));
    const locked = [
      card.getByLabelText("URL"),
      card.getByLabelText("API key"),
      card.getByLabelText("Quality profile"),
      card.getByLabelText("Root folder"),
      card.getByRole("button", { name: "Test" }),
      card.getByRole("button", { name: "Save" }),
      ...card.getAllByRole("button", { name: /^(Remove|Cancel)$/ }),
    ];
    for (const el of locked) expect(el).toHaveProperty("disabled", true);
    await act(async () => release());
    for (const el of [card.getByLabelText("URL"), card.getByRole("button", { name: "Test" })])
      expect(el).toHaveProperty("disabled", false);
  },
);

test.each([
  ["Test", "POST /managers/radarr/probe"],
  ["Save", "PUT /managers/radarr"],
])(
  "a %s that changes the address without a key shows the server's message",
  async (what, route) => {
    const message = "Enter the API key for a new address";
    const fake = bridge([radarr], {
      "POST /managers/radarr/probe": (b) =>
        (b as { apiKey?: string }).apiKey
          ? { body: probe("5.14.0") }
          : { status: 400, body: { code: "bad_request", message } },
      ...(route.startsWith("PUT")
        ? { [route]: { status: 400, body: { code: "bad_request", message } } }
        : {}),
    });
    const { radarr: card } = await show(fake);
    const user = userEvent.setup();
    if (what === "Test") {
      await user.type(card.getByLabelText("URL"), "/new");
      await user.click(card.getByRole("button", { name: "Test" }));
    } else {
      await user.click(card.getByRole("button", { name: "Save" }));
    }
    expect(card.getByRole("alert").textContent).toBe(message);
    expect(card.getByLabelText("URL").getAttribute("aria-invalid")).toBe("true");
  },
);
