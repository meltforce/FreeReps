import type { HeartRateSample } from "../api";

/** One reading, `t` in seconds since the epoch. */
export interface Reading {
  t: number;
  bpm: number;
}

/** Seconds a drawn point may average, coarsest first. */
const STEPS = [60, 30, 15, 5];

/** A window gets at least this many points, as far as STEPS allow. */
const MIN_POINTS = 40;

/** What an average may hide, in bpm, before a finer step is drawn. */
const MAX_HIDDEN_BPM = 5;

/** The share of the window that has to stay within MAX_HIDDEN_BPM. */
const WITHIN = 0.95;

/** The detail a step is measured against; below it sensor noise dominates. */
const REFERENCE_STEP = 15;

export function toReadings(samples: HeartRateSample[]): Reading[] {
  return samples.map((s) => ({ t: new Date(s.Time).getTime() / 1000, bpm: s.BPM }));
}

/**
 * Averages the readings over `step` seconds. A point sits in the middle of its
 * bucket, so the curve does not shift sideways when the step changes.
 */
export function averageOver(readings: Reading[], step: number): Reading[] {
  const out: Reading[] = [];
  if (readings.length === 0) return out;
  const origin = readings[0].t;
  let bucket = -1;
  let sum = 0;
  let count = 0;
  const flush = () => {
    if (count > 0) out.push({ t: origin + (bucket + 0.5) * step, bpm: sum / count });
  };
  for (const r of readings) {
    const b = Math.floor((r.t - origin) / step);
    if (b !== bucket) {
      flush();
      bucket = b;
      sum = 0;
      count = 0;
    }
    sum += r.bpm;
    count++;
  }
  flush();
  return out;
}

/** What the line through `points` hides of `reference`, at the WITHIN quantile. */
function hiddenBpm(points: Reading[], reference: Reading[]): number {
  if (points.length === 0 || reference.length === 0) return 0;
  let i = 0;
  const off = reference.map((r) => {
    while (i < points.length - 1 && points[i + 1].t < r.t) i++;
    const a = points[i];
    const b = points[Math.min(i + 1, points.length - 1)];
    const at = b.t > a.t ? Math.min(1, Math.max(0, (r.t - a.t) / (b.t - a.t))) : 0;
    return Math.abs(r.bpm - (a.bpm + (b.bpm - a.bpm) * at));
  });
  off.sort((a, b) => a - b);
  return off[Math.floor((off.length - 1) * WITHIN)];
}

/**
 * The seconds one drawn point averages between `from` and `to`.
 *
 * Every reading drawn makes a steady run look restless without telling more
 * than its minutes do, while the minutes flatten short intervals. So the step
 * is a minute and becomes finer for two reasons: the window is too short for
 * minutes to draw a curve, or the minutes hide changes that are really there.
 */
export function stepFor(readings: Reading[], from: number, to: number): number {
  const visible = readings.filter((r) => r.t >= from && r.t <= to);
  const reference = averageOver(visible, REFERENCE_STEP);
  for (const step of STEPS) {
    if ((to - from) / step < MIN_POINTS) continue;
    if (step <= REFERENCE_STEP || hiddenBpm(averageOver(visible, step), reference) <= MAX_HIDDEN_BPM) return step;
  }
  return STEPS[STEPS.length - 1];
}
