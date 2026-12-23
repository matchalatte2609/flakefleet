// Keeps a run up to date from the API and its event stream.
//
// Events are not durable and their numbers start over when the coordinator
// restarts, so the run is loaded again on every connection and the events are
// applied on top of it. A lost or repeated event is then put right by the next
// load.

import { ApiError, getRun, isFinal, runPath, type Run, type TestEvent } from "./api";

export type Connection = "connecting" | "live" | "reconnecting" | "finished" | "missing";

export interface LiveRun {
  run: Run | null;
  connection: Connection;
}

// The server pings every 10 seconds, so this much silence means the connection
// is dead even though the browser has not noticed.
const silenceLimit = 25_000;
// A slow reload makes up for any event that never arrived.
const reloadEvery = 15_000;
const firstRetry = 500;
const slowestRetry = 5_000;

/** Follows a run until it finishes. The returned function stops following. */
export function followRun(id: string, onChange: (live: LiveRun) => void): () => void {
  let run: Run | null = null;
  let connection: Connection = "connecting";
  let source: EventSource | null = null;
  let lastEventID = "";
  // Events that arrive while the run is loading, or null when it is not.
  let held: TestEvent[] | null = null;
  let retry = firstRetry;
  // Raised whenever the connection is replaced, so that late answers are dropped.
  let generation = 0;
  let stopped = false;
  let silence: number | undefined;
  let retryTimer: number | undefined;

  const emit = () => onChange({ run, connection });

  function close() {
    generation++;
    source?.close();
    source = null;
    held = null;
    window.clearTimeout(silence);
    window.clearTimeout(retryTimer);
  }

  function end(last: "finished" | "missing") {
    stopped = true;
    close();
    window.clearInterval(reload);
    connection = last;
    emit();
  }

  function apply(event: TestEvent) {
    if (!run) return;
    run = {
      ...run,
      tests: run.tests.map((test) =>
        // A final state never changes, so an older event must not undo it.
        test.id === event.test_id && !isFinal(test.state)
          ? { ...test, state: event.state, worker: event.worker }
          : test,
      ),
    };
  }

  function show() {
    if (run && (run.done || run.tests.every((test) => isFinal(test.state)))) {
      run = { ...run, done: true };
      end("finished");
    } else {
      emit();
    }
  }

  async function load() {
    if (held) return;
    const mine = generation;
    const events: TestEvent[] = [];
    held = events;
    try {
      const loaded = await getRun(id);
      if (mine !== generation) return;
      run = loaded;
      events.forEach(apply);
      held = null;
      connection = "live";
      retry = firstRetry;
      show();
    } catch (error) {
      if (mine !== generation) return;
      if (error instanceof ApiError && error.status === 404) end("missing");
      else reconnect();
    }
  }

  function reconnect() {
    close();
    connection = "reconnecting";
    emit();
    retryTimer = window.setTimeout(connect, retry);
    retry = Math.min(retry * 2, slowestRetry);
  }

  // The stream could not be opened or broke. Loading the run here tells whether
  // it still exists, and keeps the page moving if only the stream is broken.
  async function failed() {
    close();
    connection = "reconnecting";
    emit();
    const mine = generation;
    try {
      const loaded = await getRun(id);
      if (mine !== generation) return;
      run = loaded;
      show();
    } catch (error) {
      if (mine !== generation) return;
      if (error instanceof ApiError && error.status === 404) end("missing");
    }
    if (!stopped && mine === generation) reconnect();
  }

  function connect() {
    if (stopped) return;
    close();
    const query = lastEventID ? `?last_event_id=${encodeURIComponent(lastEventID)}` : "";
    const opened = new EventSource(`${runPath(id)}/events${query}`);
    source = opened;

    const heard = () => {
      window.clearTimeout(silence);
      silence = window.setTimeout(reconnect, silenceLimit);
    };
    const on = (name: string, handle: (message: MessageEvent<string>) => void) =>
      opened.addEventListener(name, (message) => {
        if (source !== opened) return;
        heard();
        handle(message as MessageEvent<string>);
      });

    heard();
    on("hello", (message) => {
      lastEventID = message.lastEventId;
      void load();
    });
    on("test", (message) => {
      lastEventID = message.lastEventId;
      const event = JSON.parse(message.data) as TestEvent;
      if (held) {
        held.push(event);
      } else {
        apply(event);
        show();
      }
    });
    on("ping", () => {});
    opened.onerror = () => {
      // Reconnect here rather than leave it to the browser, which gives up for
      // good after an error status.
      if (source === opened) void failed();
    };
  }

  const reload = window.setInterval(() => {
    if (connection === "live") void load();
  }, reloadEvery);

  emit();
  connect();
  return () => {
    stopped = true;
    close();
    window.clearInterval(reload);
  };
}
