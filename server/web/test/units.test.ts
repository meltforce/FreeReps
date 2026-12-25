// The frontend has no other tests. These exist because a wrong factor or a
// factor on the wrong metric shows a plausible number and raises no error.
import assert from "node:assert/strict";
import test from "node:test";
import { energyKcal } from "../src/utils/format.ts";
import {
  DEFAULT_UNITS,
  displayUnit,
  formatInUnit,
  formatTick,
  formatWeight,
  workoutDistance,
  type UnitPreferences,
} from "../src/utils/units.ts";

const US: UnitPreferences = { distance: "mi", swimming: "yd", weight: "lb", energy: "Cal" };

const near = (a: number, b: number) => assert.ok(Math.abs(a - b) < 1e-6, `${a} != ${b}`);

test("metric defaults leave unit and multiplier alone", () => {
  for (const [name, unit, mult] of [
    ["distance_walking_running", "km", 0.001],
    ["distance_swimming", "m", 1],
    ["weight_body_mass", "kg", 1],
    ["active_energy", "kcal", 1],
    ["body_fat_percentage", "%", 100],
  ] as const) {
    assert.deepEqual(displayUnit(name, unit, mult, DEFAULT_UNITS), { unit, multiplier: mult });
  }
});

test("the preference composes with the server's multiplier", () => {
  const d = displayUnit("distance_walking_running", "km", 0.001, US);
  assert.equal(d.unit, "mi");
  near(d.multiplier * 1609.344, 1);
  const s = displayUnit("distance_swimming", "m", 1, US);
  assert.equal(s.unit, "yd");
  near(s.multiplier * 22.86, 25);
  const w = displayUnit("weight_body_mass", "kg", 1, US);
  assert.equal(w.unit, "lb");
  near(w.multiplier * 45.359237, 100);
});

test("Cal renames kcal and never rescales it", () => {
  assert.deepEqual(displayUnit("active_energy", "kcal", 1, US), { unit: "Cal", multiplier: 1 });
});

test("metres that are no swim distance and compound units stay metric", () => {
  assert.equal(displayUnit("running_stride_length", "m", 1, US).unit, "m");
  assert.equal(displayUnit("body_mass_index", "kg/m²", 1, US).unit, "kg/m²");
  assert.equal(displayUnit("vo2_max", "mL/kg/min", 1, US).unit, "mL/kg/min");
});

test("a body weight above 100 keeps its decimal, a tonnage does not", () => {
  assert.equal(formatInUnit(181.66, "lb"), "181.7");
  assert.equal(formatInUnit(82.5, "kg"), "82.5");
  assert.equal(formatInUnit(181.66, "bpm"), "182");
  assert.equal(formatInUnit(12345.6, "lb"), "12\u2009346");
});

test("workout distances follow their type, whatever unit was stored", () => {
  const run = { Name: "Running", Distance: 5000, DistanceUnits: "m" };
  assert.deepEqual(workoutDistance(run, DEFAULT_UNITS), { value: "5.00", unit: "km" });
  assert.deepEqual(workoutDistance(run, US), { value: "3.11", unit: "mi" });
  const marathon = { Name: "Running", Distance: 26.2, DistanceUnits: "mi" };
  assert.deepEqual(workoutDistance(marathon, US), { value: "26.2", unit: "mi" });
  const swim = { Name: "Swimming", Distance: 1000, DistanceUnits: "yd" };
  assert.deepEqual(workoutDistance(swim, US), { value: "1\u2009000", unit: "yd" });
  assert.deepEqual(workoutDistance(swim, DEFAULT_UNITS), { value: "914", unit: "m" });
  assert.equal(workoutDistance({ Name: "Yoga", Distance: null, DistanceUnits: "" }, US), null);
});

test("ticks of a narrow range stay distinct", () => {
  for (const [lo, hi] of [[180, 180.2], [164.7, 166], [4.4, 11.6], [0, 0.02], [5000, 12000]]) {
    const step = (hi - lo) / 4;
    const labels = [0, 1, 2, 3, 4].map((i) => formatTick(lo + i * step, step));
    assert.equal(new Set(labels).size, 5, labels.join(" "));
  }
});

test("set weights and kJ energy", () => {
  assert.equal(formatWeight(102.05828325, US), "225.0 lb");
  assert.equal(formatWeight(100, DEFAULT_UNITS), "100.0 kg");
  near(energyKcal(418.4, "kJ"), 100);
  near(energyKcal(100, "kcal"), 100);
});
