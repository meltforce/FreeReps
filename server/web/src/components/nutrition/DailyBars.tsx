import { useState } from "react";
import { formatDay } from "../../utils/localDay";
import { formatNumber } from "../../utils/format";
import { ticksTo } from "../../utils/nutrition";

const GUTTER = 46;

/** Hatched, because a flat tint light enough not to read as a bar is lost on
 * dark ground. */
export const GAP_FILL =
  "repeating-linear-gradient(135deg, var(--color-neutral-400) 0 1px, transparent 1px 5px)";

interface Props {
  label: string;
  unit: string;
  height: number;
  values: { date: string; value: number | null }[];
  /** Shared by charts that are to be compared; the values' own maximum if absent. */
  max?: number;
}

/**
 * One bar per day. A day without a record gets a hatched column instead of no
 * bar, because an empty slot reads as zero.
 */
export default function DailyBars({ label, unit, height, values, max }: Props) {
  const [hovered, setHovered] = useState<number | null>(null);
  const ticks = ticksTo(max ?? Math.max(0, ...values.map((v) => v.value ?? 0)));
  const top = ticks[ticks.length - 1];
  const labelEvery = Math.max(1, Math.ceil(values.length / 6));
  const active = hovered != null ? values[hovered] : undefined;

  const describe = (v: { date: string; value: number | null }) =>
    `${formatDay(v.date, { weekday: "short", day: "numeric", month: "short" })} · ${
      v.value == null ? "not recorded" : `${formatNumber(v.value, 0)} ${unit}`
    }`;

  return (
    <div>
      <div
        className="flex items-baseline justify-between gap-3"
        style={{ marginBottom: 14 }}
      >
        <span className="kick">
          {label} <span style={{ textTransform: "none" }}>({unit})</span>
        </span>
        <span
          className="num"
          style={{ font: "600 12px var(--font-body)", whiteSpace: "nowrap" }}
        >
          {active ? describe(active) : " "}
        </span>
      </div>

      {/* The table on the page carries the same figures as text. */}
      <div style={{ display: "flex" }} aria-hidden>
        <div style={{ flex: 1, minWidth: 0 }}>
          <div
            style={{ position: "relative", height }}
            onMouseLeave={() => setHovered(null)}
          >
            {ticks.map((t) => (
              <div
                key={t}
                style={{
                  position: "absolute",
                  left: 0,
                  right: 0,
                  bottom: `${(t / top) * 100}%`,
                  height: 1,
                  background:
                    t === 0 ? "var(--color-neutral-500)" : "var(--color-neutral-300)",
                }}
              />
            ))}
            <div style={{ position: "absolute", inset: 0, display: "flex" }}>
              {values.map((v, i) => (
                <div
                  key={v.date}
                  title={describe(v)}
                  onMouseEnter={() => setHovered(i)}
                  onClick={() => setHovered(i)}
                  style={{
                    flex: 1,
                    minWidth: 0,
                    display: "flex",
                    alignItems: "flex-end",
                    justifyContent: "center",
                    background:
                      hovered === i ? "var(--color-data-band)" : undefined,
                  }}
                >
                  {v.value == null ? (
                    <div
                      style={{
                        width: "100%",
                        height: "100%",
                        background: GAP_FILL,
                      }}
                    />
                  ) : (
                    <div
                      style={{
                        width: "64%",
                        maxWidth: 28,
                        height: `${(v.value / top) * 100}%`,
                        // A recorded zero stays visible.
                        minHeight: 2,
                        background: "var(--color-data-3)",
                      }}
                    />
                  )}
                </div>
              ))}
            </div>
          </div>

          <div style={{ display: "flex", marginTop: 6 }}>
            {values.map((v, i) => (
              <div
                key={v.date}
                style={{
                  flex: 1,
                  minWidth: 0,
                  display: "flex",
                  justifyContent: "center",
                  font: "400 10px var(--font-body)",
                  color: "var(--color-neutral-600)",
                  whiteSpace: "nowrap",
                }}
              >
                {/* Counted from the middle of each step, so that no label
                    hangs over an edge. */}
                {i % labelEvery === Math.floor(labelEvery / 2) ? (
                  <span>{formatDay(v.date, { day: "numeric", month: "short" })}</span>
                ) : null}
              </div>
            ))}
          </div>
        </div>

        <div style={{ width: GUTTER, flex: "none", position: "relative", height }}>
          {ticks.map((t) => (
            <span
              key={t}
              className="num"
              style={{
                position: "absolute",
                left: 8,
                bottom: `calc(${(t / top) * 100}% - 7px)`,
                font: "400 11px/14px var(--font-body)",
                color: "var(--color-neutral-600)",
              }}
            >
              {formatNumber(t)}
            </span>
          ))}
        </div>
      </div>
    </div>
  );
}
