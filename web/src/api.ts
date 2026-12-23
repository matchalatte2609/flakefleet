// The shapes of the coordinator's JSON API, as in internal/httpapi.

export type TestState = "QUEUED" | "LEASED" | "PASSED" | "FAILED" | "FLAKY" | "TIMED_OUT";

export interface Test {
  id: string;
  name: string;
  state: TestState;
  worker?: string;
}

export interface Run {
  id: string;
  binary_hash: string;
  done: boolean;
  tests: Test[];
}

export interface Suite {
  name: string;
  tests: number;
}

export interface TestEvent {
  test_id: string;
  state: TestState;
  worker?: string;
  at: string;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

export function isFinal(state: TestState): boolean {
  return state !== "QUEUED" && state !== "LEASED";
}

export function runPath(id: string): string {
  return `/api/runs/${encodeURIComponent(id)}`;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, { ...init, signal: AbortSignal.timeout(10_000) });
  if (!response.ok) {
    const body = (await response.json().catch(() => ({}))) as { error?: string };
    throw new ApiError(response.status, body.error ?? `${response.status} ${response.statusText}`);
  }
  return (await response.json()) as T;
}

export const getRun = (id: string) => request<Run>(runPath(id), { cache: "no-store" });

export const getSuites = async () => (await request<{ suites: Suite[] }>("/api/suites")).suites;

export const createRun = (suite: string) =>
  request<Run>("/api/runs", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ suite }),
  });
