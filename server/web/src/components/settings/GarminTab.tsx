import { useCallback, useEffect, useState } from "react";
import {
  disconnectGarmin,
  fetchGarminStatus,
  saveGarminCredentials,
  triggerGarminSync,
  type GarminStatus,
} from "../../api";
import { MONO, TabHeader } from "./parts";

const KEY_PAGE = "https://connect.garmin.com/app/settings/personalApiToken";

const NOTE = {
  font: "400 12px/1.5 var(--font-body)",
  color: "var(--color-neutral-600)",
  margin: "6px 0 0",
} as const;

/** "412 runs imported · 38 added to existing workouts · …", empty parts left out. */
function countsText(counts: GarminStatus["counts"]): string {
  const c = counts ?? {};
  return [
    [c.imported, "runs imported"],
    [c.merged, "added to existing workouts"],
    [c.skipped, "skipped"],
    [c.pending, "to be retried"],
    [c.failed, "failed"],
  ]
    .filter(([n]) => n)
    .map(([n, label]) => `${n} ${label}`)
    .join(" · ");
}

export default function GarminTab() {
  const [status, setStatus] = useState<GarminStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [apiKey, setApiKey] = useState("");
  const [expiresOn, setExpiresOn] = useState("");
  const [saving, setSaving] = useState(false);

  const load = useCallback(() => {
    fetchGarminStatus()
      .then((s) => {
        setStatus(s);
        setError(null);
      })
      .catch((e) => setError(e.message));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  // The first import runs for minutes; the counts follow it.
  const running = status?.running === true;
  useEffect(() => {
    if (!running) return;
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [running, load]);

  async function run(action: () => Promise<void>, fallback: string) {
    setError(null);
    try {
      await action();
      // The sync starts in the background after the response.
      setTimeout(load, 500);
      return true;
    } catch (e) {
      setError(e instanceof Error ? e.message : fallback);
      return false;
    }
  }

  async function handleSave() {
    setSaving(true);
    if (await run(() => saveGarminCredentials(apiKey, expiresOn), "Failed to save API key")) {
      setApiKey("");
      setExpiresOn("");
    }
    setSaving(false);
  }

  async function handleDisconnect() {
    if (
      !confirm("Disconnect Garmin? The API key is removed. Runs already imported stay in the database.")
    ) {
      return;
    }
    await run(disconnectGarmin, "Disconnect failed");
  }

  const form = (
    <>
      <div className="field" style={{ marginBottom: 14 }}>
        <label htmlFor="garmin-key">API key</label>
        <input
          id="garmin-key"
          className="input"
          style={MONO}
          type="password"
          autoComplete="off"
          value={apiKey}
          onChange={(e) => setApiKey(e.target.value)}
          placeholder="Garmin Personal API key"
        />
      </div>
      <div className="field" style={{ marginBottom: 16 }}>
        <label htmlFor="garmin-expires">Key expires on</label>
        <input
          id="garmin-expires"
          className="input"
          style={MONO}
          type="date"
          value={expiresOn}
          onChange={(e) => setExpiresOn(e.target.value)}
        />
        <p style={NOTE}>
          The date Garmin showed when you created the key. FreeReps cannot read it
          and sends an alert 14 days ahead.
        </p>
      </div>
      <button
        type="button"
        className="btn btn-primary"
        onClick={handleSave}
        disabled={saving || !apiKey || !expiresOn}
      >
        {saving ? "Verifying…" : "Save API key"}
      </button>
    </>
  );

  return (
    <>
      <TabHeader title="Garmin">
        Imports your runs from Garmin Connect, the whole history first and new
        runs every hour. Create a key on the{" "}
        <a href={KEY_PAGE} target="_blank" rel="noreferrer">
          Personal API page
        </a>{" "}
        in Garmin Connect.
      </TabHeader>

      {error ? (
        <p style={{ color: "var(--color-accent-700)", fontSize: 13, paddingTop: 16 }}>
          {error}{" "}
          <button type="button" className="btn btn-ghost" onClick={load}>
            Retry
          </button>
        </p>
      ) : null}

      {!status ? (
        <p style={{ color: "var(--color-neutral-600)", fontSize: 13, paddingTop: 16 }}>Loading…</p>
      ) : !status.configured ? (
        <div style={{ paddingTop: 20, maxWidth: 520 }}>
          {form}
          <p style={{ ...NOTE, marginTop: 16 }}>
            A run that is already here from another source is not stored twice: it
            gains the route and heart rate it lacks.
          </p>
        </div>
      ) : (
        <>
          <div
            style={{
              border: "2px solid var(--color-text)",
              padding: "22px 24px",
              marginTop: 20,
            }}
          >
            <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
              <span style={{ width: 11, height: 11, background: "var(--color-accent)" }} />
              <span style={{ font: "600 14px var(--font-body)" }}>Connected</span>
              <span style={{ marginLeft: "auto", display: "flex", gap: 8 }}>
                <button
                  type="button"
                  className="btn btn-secondary"
                  style={{ fontSize: 12 }}
                  onClick={() => run(triggerGarminSync, "Sync failed")}
                  disabled={running}
                >
                  {running ? "Syncing…" : "Sync now"}
                </button>
                <button
                  type="button"
                  className="btn btn-ghost"
                  style={{ fontSize: 12 }}
                  onClick={handleDisconnect}
                >
                  Disconnect
                </button>
              </span>
            </div>
            <div style={{ ...NOTE, marginTop: 8 }}>
              Key expires on {status.key_expires_on}
              {status.last_sync
                ? ` · last sync ${new Date(status.last_sync).toLocaleString("en-GB")}`
                : " · first import not finished"}
            </div>
            {countsText(status.counts) ? (
              <div style={{ ...NOTE, marginTop: 4 }}>{countsText(status.counts)}</div>
            ) : null}
          </div>

          <div style={{ paddingTop: 24, maxWidth: 520 }}>
            <div className="kick" style={{ marginBottom: 12 }}>
              Replace API key
            </div>
            {form}
          </div>
        </>
      )}
    </>
  );
}
