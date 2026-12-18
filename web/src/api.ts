import type { Host } from "./host.ts";

/** A failed response, carrying its HTTP status. */
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

/** Calls the bridge as JSON; a failed response throws an `ApiError` with its `message`. */
export async function call<T>(
  host: Host,
  path: string,
  init: { method?: string; body?: unknown } = {},
): Promise<T> {
  const res = await host.fetch(path, {
    method: init.method,
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: init.body === undefined ? undefined : JSON.stringify(init.body),
  });
  if (!res.ok) {
    const err = (await res.json().catch(() => null)) as { message?: string } | null;
    throw new ApiError(err?.message ?? `${res.status} ${res.statusText}`.trim(), res.status);
  }
  return (res.status === 204 ? undefined : await res.json()) as T;
}

/** The message of whatever a failed action threw. */
export const messageOf = (x: unknown) => (x instanceof Error ? x.message : String(x));
