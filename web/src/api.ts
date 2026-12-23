// The shapes of the coordinator's JSON API, as in internal/httpapi.

export type TestState = "QUEUED" | "LEASED" | "PASSED" | "FAILED" | "FLAKY" | "TIMED_OUT";

export interface Test {
  id: string;
  name: string;
  state: TestState;
  worker?: string;
  // A pass taken from an earlier run, so no worker ran it in this one.
  cached?: boolean;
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

export type Outcome = "PASSED" | "FAILED" | "TIMED_OUT";

// One recorded execution of one test, on the run's timeline.
export interface Execution {
  test_id: string;
  name: string;
  worker: string;
  attempt: number;
  execution: number;
  outcome: Outcome;
  start_ms: number;
  duration_ms: number;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    // The visitor's own unfinished run, when that is why a new one was refused.
    readonly runID?: string,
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
    const body = (await response.json().catch(() => ({}))) as { error?: string; run_id?: string };
    throw new ApiError(response.status, body.error ?? `${response.status} ${response.statusText}`, body.run_id);
  }
  return (await response.json()) as T;
}

export const getRun = (id: string) => request<Run>(runPath(id), { cache: "no-store" });

export const getTimeline = async (id: string) =>
  (await request<{ executions: Execution[] }>(`${runPath(id)}/timeline`, { cache: "no-store" })).executions;

const getSuiteList = () => request<{ suites: Suite[]; kill?: boolean }>("/api/suites");

export const getSuites = async () => (await getSuiteList()).suites;

// Whether this coordinator offers the kill button.
export const getCanKill = async () => (await getSuiteList()).kill === true;

export async function killWorker(run: string, worker: string): Promise<void> {
  const response = await fetch(`${runPath(run)}/kill`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ worker }),
    signal: AbortSignal.timeout(10_000),
  });
  if (!response.ok) {
    const body = (await response.json().catch(() => ({}))) as { error?: string };
    throw new ApiError(response.status, body.error ?? `${response.status} ${response.statusText}`);
  }
}

export const createRun = (suite: string, cache: boolean) =>
  request<Run>("/api/runs", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ suite, cache }),
  });
