import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { saveUnits } from "../../api";
import { UNITS_KEY, useUnits } from "../../hooks/useUnits";
import type { UnitPreferences } from "../../utils/units";
import { Row } from "./parts";

const CHOICES: {
  key: keyof UnitPreferences;
  label: string;
  options: { value: string; label: string }[];
}[] = [
  { key: "distance", label: "Distance", options: [{ value: "km", label: "km" }, { value: "mi", label: "mi" }] },
  { key: "swimming", label: "Swimming", options: [{ value: "m", label: "m" }, { value: "yd", label: "yd" }] },
  { key: "weight", label: "Weight", options: [{ value: "kg", label: "kg" }, { value: "lb", label: "lb" }] },
  { key: "energy", label: "Energy", options: [{ value: "kcal", label: "kcal" }, { value: "Cal", label: "Cal" }] },
];

/** Units of measure, saved per user on the server as soon as one is picked. */
export default function UnitsRows() {
  const queryClient = useQueryClient();
  const units = useUnits();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function pick(key: keyof UnitPreferences, value: string) {
    const next = { ...units, [key]: value } as UnitPreferences;
    setSaving(true);
    setError(null);
    try {
      await saveUnits(next);
      queryClient.setQueryData(UNITS_KEY, next);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Save failed");
    } finally {
      setSaving(false);
    }
  }

  return (
    <Row label="Units of measure">
      <div style={{ display: "flex", flexWrap: "wrap", gap: "12px 28px" }}>
        {CHOICES.map((c) => (
          <div key={c.key}>
            <div className="kick" style={{ marginBottom: 6 }}>
              {c.label}
            </div>
            <span className="seg" role="radiogroup" aria-label={`${c.label} unit`}>
              {c.options.map((o) => (
                <label key={o.value} className="seg-opt">
                  <input
                    type="radio"
                    name={`unit-${c.key}`}
                    value={o.value}
                    checked={units[c.key] === o.value}
                    disabled={saving}
                    onChange={() => pick(c.key, o.value)}
                  />
                  {o.label}
                </label>
              ))}
            </span>
          </div>
        ))}
      </div>
      <p
        style={{
          font: "400 12px var(--font-body)",
          color: error ? "var(--color-negative-700)" : "var(--color-neutral-600)",
          margin: "8px 0 0",
        }}
      >
        {error ??
          "Changes what this dashboard shows and exports. Stored data, the API and MCP stay metric."}
      </p>
    </Row>
  );
}
