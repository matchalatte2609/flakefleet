// What each worker ran and when, from the run's recorded executions. A test that
// is still leased has no execution yet, so it is only counted in its lane.

import { useEffect, useMemo, useState } from "react";

import { getCanKill, getTimeline, killWorker, type Execution, type Outcome, type Test } from "./api";

const refreshEvery = 2_000;

const outcomes: Outcome[] = ["PASSED", "FAILED", "TIMED_OUT"];
// The mark tells the outcomes apart without relying on colour.
const marks: Record<Outcome, string> = { PASSED: "", FAILED: "✕", TIMED_OUT: "⏱" };
const zooms = [1, 4, 16, 64];

// Starts are estimates that are off by the time a report takes, so bars that
// overlap by less than this share a row.
const slack = 20;

interface Lane {
  worker: string;
  // Rows of bars that do not overlap: a worker may run several tests at once.
  rows: Execution[][];
  ran: number;
  running: number;
}

function toLanes(executions: Execution[], tests: Test[]): Lane[] {
  const lanes = new Map<string, Lane>();
  const lane = (worker: string) => {
    let found = lanes.get(worker);
    if (!found) {
      found = { worker, rows: [], ran: 0, running: 0 };
      lanes.set(worker, found);
    }
    return found;
  };
  // They arrive earliest start first.
  for (const e of executions) {
    const { rows } = lane(e.worker);
    lane(e.worker).ran++;
    const row = rows.find((r) => {
      const last = r[r.length - 1]!;
      return last.start_ms + last.duration_ms <= e.start_ms + slack;
    });
    if (row) row.push(e);
    else rows.push([e]);
  }
  for (const test of tests) {
    if (test.state === "LEASED" && test.worker) lane(test.worker).running++;
  }
  return [...lanes.values()].sort((a, b) => a.worker.localeCompare(b.worker, undefined, { numeric: true }));
}

function duration(ms: number): string {
  if (ms < 1) return `${ms.toFixed(2)} ms`;
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)} s`;
  return `${Math.floor(ms / 60_000)} min ${Math.round((ms % 60_000) / 1000)} s`;
}

// A round step that puts at most `most` ticks on the axis.
function tickStep(total: number, most: number): number {
  const least = total / most;
  const power = 10 ** Math.floor(Math.log10(least));
  return [1, 2, 5, 10].map((n) => n * power).find((step) => step >= least) ?? 10 * power;
}

function describe(e: Execution): string {
  const again = e.execution > 1 ? `, execution ${e.execution}` : "";
  return `${e.name}: ${e.outcome} on ${e.worker}, started at ${duration(e.start_ms)}, took ${duration(e.duration_ms)}${again}`;
}

function useTimeline(id: string, finished: boolean) {
  const [executions, setExecutions] = useState<Execution[]>([]);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let current = true;
    let timer: number | undefined;
    // One request at a time. After the run has finished, one that succeeds is enough.
    const load = async () => {
      let ok = true;
      try {
        const loaded = await getTimeline(id);
        if (!current) return;
        setExecutions(loaded);
      } catch {
        if (!current) return;
        ok = false;
      }
      setFailed(!ok);
      if (!finished || !ok) timer = window.setTimeout(load, refreshEvery);
    };
    void load();
    return () => {
      current = false;
      window.clearTimeout(timer);
    };
  }, [id, finished]);
  return { executions, failed };
}

export function Timeline({ id, finished, tests }: { id: string; finished: boolean; tests: Test[] }) {
  const { executions, failed } = useTimeline(id, finished);
  const [zoom, setZoom] = useState(1);
  const [picked, setPicked] = useState<Execution | null>(null);
  const [table, setTable] = useState(false);
  const [canKill, setCanKill] = useState(false);
  const [killNote, setKillNote] = useState("");
  useEffect(() => {
    let current = true;
    getCanKill().then(
      (can) => current && setCanKill(can),
      () => {},
    );
    return () => {
      current = false;
    };
  }, []);

  async function kill(worker: string) {
    try {
      await killWorker(id, worker);
      setKillNote(
        `Told ${worker} to die. Its tests move to another worker when its lease runs out, in up to 15 s.`,
      );
    } catch (failure) {
      setKillNote(`Could not kill ${worker}: ${failure instanceof Error ? failure.message : String(failure)}`);
    }
  }
  const lanes = useMemo(() => toLanes(executions, tests), [executions, tests]);

  const total = Math.max(1, ...executions.map((e) => e.start_ms + e.duration_ms));
  const step = tickStep(total, 8 * zoom);
  const ticks = Array.from({ length: Math.floor(total / step) + 1 }, (_, i) => i * step);
  const percent = (ms: number) => `${(100 * ms) / total}%`;

  return (
    <section className="timeline" aria-labelledby="timeline-title">
      <div className="timeline-head">
        <h3 id="timeline-title">Worker timeline</h3>
        <label>
          Zoom{" "}
          <select value={zoom} onChange={(event) => setZoom(Number(event.target.value))}>
            {zooms.map((z) => (
              <option key={z} value={z}>
                {z}×
              </option>
            ))}
          </select>
        </label>
        <ul className="legend">
          {outcomes.map((outcome) => (
            <li key={outcome}>
              <span className={`swatch ${outcome}`} aria-hidden="true">
                {marks[outcome]}
              </span>
              {outcome}
            </li>
          ))}
          <li>
            <span className="swatch PASSED rerun" aria-hidden="true" />
            rerun
          </li>
        </ul>
        {failed && <span role="alert">The timeline could not be loaded, trying again.</span>}
      </div>

      {killNote && <p role="status">{killNote}</p>}
      {lanes.length === 0 ? (
        <p>
          {tests.length > 0 && tests.every((test) => test.cached)
            ? "No worker ran anything: every test was taken from the cache."
            : "No worker has run a test yet."}
        </p>
      ) : (
        <>
          <div className="lanes" tabIndex={0} role="group" aria-label="Executions by worker">
            <div className="track-area" style={{ width: `${zoom * 100}%` }}>
              {lanes.map((lane) => (
                <div className="lane" key={lane.worker} data-worker={lane.worker}>
                  <div className="lane-name">
                    <span>
                      <strong>{lane.worker}</strong> {lane.ran} run{lane.running > 0 && `, ${lane.running} leased`}
                    </span>
                    {canKill && lane.running > 0 && (
                      <button type="button" className="kill" onClick={() => void kill(lane.worker)}>
                        Kill {lane.worker}
                      </button>
                    )}
                  </div>
                  {lane.rows.map((row, i) => (
                    <div className="track" key={i}>
                      {row.map((e) => (
                        <button
                          type="button"
                          key={`${e.test_id}-${e.execution}`}
                          className={`bar ${e.outcome}${e.execution > 1 ? " rerun" : ""}`}
                          style={{ left: percent(e.start_ms), width: percent(e.duration_ms) }}
                          title={describe(e)}
                          aria-label={describe(e)}
                          onMouseEnter={() => setPicked(e)}
                          onFocus={() => setPicked(e)}
                          onClick={() => setPicked(e)}
                        >
                          {marks[e.outcome]}
                        </button>
                      ))}
                    </div>
                  ))}
                </div>
              ))}
              <div className="axis" aria-hidden="true">
                {ticks.map((t) => (
                  <span key={t} style={{ left: percent(t) }}>
                    {t === 0 ? "0" : duration(t)}
                  </span>
                ))}
              </div>
            </div>
          </div>
          <p className="picked">{picked ? describe(picked) : "Point at a bar, or tab to it, to see what it was."}</p>
          <details onToggle={(event) => setTable(event.currentTarget.open)}>
            <summary>As a table ({executions.length} executions)</summary>
            {table && (
              <div className="table-scroll">
                <table>
                  <thead>
                    <tr>
                      <th>Worker</th>
                      <th>Test</th>
                      <th>Execution</th>
                      <th>Outcome</th>
                      <th>Started</th>
                      <th>Took</th>
                    </tr>
                  </thead>
                  <tbody>
                    {executions.map((e) => (
                      <tr key={`${e.test_id}-${e.execution}`}>
                        <td>{e.worker}</td>
                        <td>{e.name}</td>
                        <td>{e.execution}</td>
                        <td>{e.outcome}</td>
                        <td>{duration(e.start_ms)}</td>
                        <td>{duration(e.duration_ms)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </details>
        </>
      )}
    </section>
  );
}
