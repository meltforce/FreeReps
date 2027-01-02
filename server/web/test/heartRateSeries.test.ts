// The step decides whether intervals are visible and whether a steady run looks
// restless. Both failures draw a plausible curve and raise no error. All heart
// rates here are invented.
import assert from "node:assert/strict";
import test from "node:test";
import { averageOver, stepFor, type Reading } from "../src/utils/heartRateSeries.ts";

/** Readings every 5 s with a deterministic sensor noise of up to 3 bpm. */
function readings(minutes: number, bpm: (s: number) => number): Reading[] {
  return Array.from({ length: minutes * 12 }, (_, i) => ({ t: i * 5, bpm: bpm(i * 5) + 3 * Math.sin(i * 2.4) }));
}
const step = (r: Reading[]) => stepFor(r, r[0].t, r[r.length - 1].t);
/** Work and rest of equal length; the heart rate follows with a delay. */
const intervals = (half: number) => (s: number) => 145 - 25 * Math.cos((Math.PI * s) / half);

// Catches a steady run being drawn in more detail than its minutes.
test("a steady run keeps one point per minute", () => {
  assert.equal(step(readings(60, (s) => 140 + s / 300)), 60);
});

// Catches short intervals being averaged away in a long workout.
test("intervals in a long workout are drawn finer and keep their peaks", () => {
  const r = readings(60, intervals(60));
  const s = step(r);
  assert.ok(s <= 30, `step ${s}`);
  assert.ok(Math.max(...averageOver(r, s).map((p) => p.bpm)) > 160);
});

// Catches a short workout staying a handful of points.
test("a short steady workout gets enough points for a curve", () => {
  const r = readings(12, () => 140);
  assert.ok(averageOver(r, step(r)).length >= 40);
});

// Catches zooming into a steady run showing the same few minutes, enlarged.
test("a zoomed range is drawn finer than the whole", () => {
  const r = readings(60, () => 140);
  assert.ok(stepFor(r, 600, 1200) < step(r));
});

// Catches points being invented in a pause, or the curve moving sideways.
test("averages sit in the middle of their bucket and skip a pause", () => {
  const r = [0, 30, 300, 330].map((t) => ({ t, bpm: 100 + t / 10 }));
  assert.deepEqual(averageOver(r, 60), [{ t: 30, bpm: 101.5 }, { t: 330, bpm: 131.5 }]);
});
