import { useEffect, useState, useSyncExternalStore, type FormEvent } from "react";

import { ApiError, createRun, getSuites, type Suite, type TestState } from "./api";
import { followRun, type Connection, type LiveRun } from "./live";
import { Timeline } from "./Timeline";

const states: TestState[] = ["QUEUED", "LEASED", "PASSED", "FLAKY", "FAILED", "TIMED_OUT"];

const connectionText: Record<Connection, string> = {
  connecting: "Connecting…",
  live: "Live",
  reconnecting: "Connection lost, reconnecting…",
  finished: "Finished",
  missing: "Not found",
};

// The run on show is named in the address, as #/runs/12, so that a reload keeps it.
function useRunID(): string {
  return useSyncExternalStore(
    (changed) => {
      window.addEventListener("hashchange", changed);
      return () => window.removeEventListener("hashchange", changed);
    },
    () => /^#\/runs\/([\w-]+)$/.exec(window.location.hash)?.[1] ?? "",
  );
}

export function App() {
  const id = useRunID();
  return (
    <main>
      <h1>
        <a href="#/">flakefleet</a>
      </h1>
      <StartRun />
      {id && <RunView key={id} id={id} />}
    </main>
  );
}

function StartRun() {
  const [suites, setSuites] = useState<Suite[]>([]);
  const [chosen, setChosen] = useState("");
  const [error, setError] = useState("");
  const [running, setRunning] = useState("");
  const [cache, setCache] = useState(false);
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let current = true;
    let timer: number | undefined;
    getSuites().then(
      (loaded) => {
        if (!current) return;
        setSuites(loaded);
        setError("");
      },
      () => {
        if (!current) return;
        setError("The coordinator cannot be reached.");
        timer = window.setTimeout(() => setAttempt((n) => n + 1), 3_000);
      },
    );
    return () => {
      current = false;
      window.clearTimeout(timer);
    };
  }, [attempt]);

  // shop takes long enough for a visitor to kill a worker while it runs.
  const suite = chosen || (suites.find((s) => s.name === "shop") ?? suites[0])?.name || "";

  async function start(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    setRunning("");
    try {
      const run = await createRun(suite, cache);
      window.location.hash = `#/runs/${run.id}`;
    } catch (failure) {
      setError(`Could not start the run: ${failure instanceof Error ? failure.message : String(failure)}`);
      setRunning((failure instanceof ApiError && failure.runID) || "");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={start}>
      <label>
        Suite{" "}
        <select value={suite} onChange={(event) => setChosen(event.target.value)}>
          {suites.map((s) => (
            <option key={s.name} value={s.name}>
              {s.name} ({s.tests} tests)
            </option>
          ))}
        </select>
      </label>
      <label title="Tests that passed cleanly before, in the same test binary, are not run again">
        <input type="checkbox" checked={cache} onChange={(event) => setCache(event.target.checked)} /> Use cached passes
      </label>
      <button disabled={busy || !suite}>Start run</button>
      {error && <span role="alert">{error}</span>}
      {running && <a href={`#/runs/${running}`}>Show run {running}</a>}
    </form>
  );
}

function RunView({ id }: { id: string }) {
  const [{ run, connection }, setLive] = useState<LiveRun>({ run: null, connection: "connecting" });
  useEffect(() => followRun(id, setLive), [id]);

  const tests = run?.tests ?? [];
  const cached = tests.filter((test) => test.cached).length;
  return (
    <section>
      <header>
        <h2>Run {id}</h2>
        <span className={`connection ${connection}`} role="status">
          {connectionText[connection]}
        </span>
      </header>
      {connection === "missing" ? (
        <p>
          The coordinator has no run {id}. It may have restarted without keeping it. Start a new run.
        </p>
      ) : (
        <>
          <ul className="counts">
            {states.map((state) => (
              <li key={state} className={state} data-state={state}>
                {state} <strong>{tests.filter((test) => test.state === state).length}</strong>
              </li>
            ))}
            {cached > 0 && (
              <li className="CACHED">
                from the cache <strong>{cached}</strong>
              </li>
            )}
          </ul>
          <Timeline id={id} finished={connection === "finished"} tests={tests} />
          <h3>Tests</h3>
          <ul className="grid">
            {tests.map((test) => (
              <li
                key={test.id}
                className={test.cached ? `${test.state} cached` : test.state}
                data-id={test.id}
                data-state={test.state}
              >
                <span className="name" title={test.name}>
                  {test.name}
                </span>
                <span>{test.state}</span>
                <span className="worker">{test.cached ? "cached" : (test.worker ?? "—")}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}
