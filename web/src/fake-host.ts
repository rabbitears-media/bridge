import type { Host } from "./host.ts";

type Reply = { status?: number; body?: unknown };
export type Handler = Reply | ((body: unknown) => Reply);
export type Call = { method: string; path: string; body: unknown };

/** A host whose fetch is routed by "METHOD /path"; an unrouted request fails the test. */
export function fakeHost(routes: Record<string, Handler>) {
  const calls: Call[] = [];
  const host: Host = {
    version: 1,
    path: "managers",
    navigate() {},
    async fetch(path, init) {
      const method = init?.method ?? "GET";
      const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, path, body });
      const route = routes[`${method} ${path}`];
      if (!route) throw new Error(`unrouted ${method} ${path}`);
      const { status = 200, body: out } = typeof route === "function" ? route(body) : route;
      return new Response(out === undefined ? null : JSON.stringify(out), { status });
    },
  };
  return { host, calls, routes };
}
