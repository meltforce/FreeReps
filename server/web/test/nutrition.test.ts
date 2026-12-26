import assert from "node:assert/strict";
import test from "node:test";
import { localDay, shiftDay } from "../src/utils/localDay.ts";
import { averageOfRecorded, ticksTo } from "../src/utils/nutrition.ts";

const day = (date: string, energy_kcal: number | null) => ({
  date, energy_kcal, protein_g: null, carbohydrates_g: null, fat_g: null,
});

// Catches the page opening on yesterday, or on tomorrow, around midnight.
test("today is the day in the zone of the browser", () => {
  const at = new Date("2026-03-01T23:30:00Z");
  assert.equal(localDay(at, "UTC"), "2026-03-01");
  assert.equal(localDay(at, "Europe/Berlin"), "2026-03-02");
  assert.equal(localDay(at, "America/New_York"), "2026-03-01");
});

// Catches a window that loses or repeats a day at a clock change.
test("shifting a day crosses a clock change", () => {
  assert.equal(shiftDay("2026-03-30", -1), "2026-03-29");
  assert.equal(shiftDay("2026-03-01", -1), "2026-02-28");
  assert.equal(shiftDay("2026-10-24", 2), "2026-10-26");
});

// Catches an unrecorded day pulling the average down as if it were 0, and the
// unfinished current day doing the same.
test("the average covers recorded, finished days only", () => {
  const days = [day("2026-03-01", 2000), day("2026-03-02", null), day("2026-03-03", 1000), day("2026-03-04", 100)];
  assert.deepEqual(averageOfRecorded(days, "energy_kcal", "2026-03-04"), { value: 1500, count: 2 });
  assert.equal(averageOfRecorded(days, "protein_g", "2026-03-04"), null);
});

// Catches a recorded 0 being left out like a missing day.
test("a recorded zero counts towards the average", () => {
  const days = [day("2026-03-01", 0), day("2026-03-02", 1000)];
  assert.deepEqual(averageOfRecorded(days, "energy_kcal", "2026-03-04"), { value: 500, count: 2 });
});

// Catches the tallest bar reaching past the top of the chart.
test("the axis ends at or above the highest value", () => {
  assert.deepEqual(ticksTo(2150), [0, 1000, 2000, 3000]);
  assert.deepEqual(ticksTo(200), [0, 50, 100, 150, 200]);
  for (const max of [0, 0.3, 7, 99, 101, 4999]) assert.ok(ticksTo(max).at(-1)! >= max);
});
