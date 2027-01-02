// The frontend has no other tests. These exist because a wrong factor or a
// factor on the wrong metric shows a plausible number and raises no error.
import assert from "node:assert/strict";
import test from "node:test";
import { energyKcal } from "../src/utils/format.ts";
import {
  DEFAULT_UNITS,
  displayUnit,
  displayReading,
  formatInUnit,
  formatTick,
  formatWeight,
  workoutDistance,
  workoutPace,
  workoutElevation,
  type UnitPreferences,
} from "../src/utils/units.ts";

const US: UnitPreferences = { ...DEFAULT_UNITS, temperature: "°F", speed: "mph", elevation: "ft", distance: "mi", swimming: "yd", weight: "lb", energy: "Cal" };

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

// Detect wrong factors, double conversions and accidental changes to other lengths.
test("elevation and speed follow independent preferences", () => {
  assert.deepEqual(workoutElevation(30.48, US), { value: "100", unit: "ft" });
  assert.equal(workoutElevation(30, DEFAULT_UNITS).unit, "m");
  for (const name of ["running_speed", "walking_speed", "cycling_speed"]) {
    const mph = displayUnit(name, "m/s", 1, US);
    assert.equal(mph.unit, "mph");
    near(2.68224 * mph.multiplier, 6);
    near(displayUnit(name, "m/s", 2, { ...US, speed: "km/h" }).multiplier, 7.2);
    assert.equal(displayUnit(name, "m/s", 1, DEFAULT_UNITS).multiplier, 1);
  }
  assert.equal(displayUnit("running_speed", "mph", 1, US).multiplier, 1);
});

// Pace must round before splitting minutes and seconds and never divide by zero.
test("pace uses total duration and distance in the user's unit", () => {
  const run = { Name: "Running", DurationSec: 600, Distance: 1609.344, DistanceUnits: "m" };
  assert.deepEqual(workoutPace(run, US), { label: "Avg pace", value: "10:00", unit: "min/mi" });
  assert.deepEqual(workoutPace(run, DEFAULT_UNITS), { label: "Avg pace", value: "6:13", unit: "min/km" });
  assert.equal(workoutPace({ ...run, DurationSec: 599.8 }, US)?.value, "10:00");
  assert.equal(workoutPace({ ...run, Name: "Yoga" }, US), null);
  for (const Distance of [null, 0, -1, Infinity]) assert.equal(workoutPace({ ...run, Distance }, US), null);
  for (const DurationSec of [0, -1, NaN]) assert.equal(workoutPace({ ...run, DurationSec }, US), null);
});

// Catches a type shown in another type's form, or a setting that reaches the
// wrong one: 25 min/km for a swim looks like a number and means nothing.
test("pace and speed take the form of the workout type", () => {
  const w = (Name: string, DurationSec: number, Distance: number) => ({ Name, DurationSec, Distance, DistanceUnits: "m" });
  const text = (x: ReturnType<typeof workoutPace>) => x && `${x.label} ${x.value} ${x.unit}`;
  assert.equal(text(workoutPace(w("Walking", 720, 1000), DEFAULT_UNITS)), "Avg pace 12:00 min/km");
  assert.equal(text(workoutPace(w("Walking", 1200, 1609.344), US)), "Avg pace 20:00 min/mi");
  assert.equal(text(workoutPace(w("Swimming", 1500, 1000), DEFAULT_UNITS)), "Avg pace 2:30 min/100 m");
  assert.equal(text(workoutPace(w("Swimming", 1200, 914.4), US)), "Avg pace 2:00 min/100 yd");
  assert.equal(text(workoutPace(w("Rowing", 1200, 5000), US)), "Avg pace 2:00 min/500 m");
  assert.equal(text(workoutPace(w("Cycling", 3600, 30000), { ...DEFAULT_UNITS, speed: "km/h" })), "Avg speed 30.0 km/h");
  assert.equal(text(workoutPace(w("Cycling", 3600, 32186.88), US)), "Avg speed 20.0 mph");
});

// An offset applied to a delta produces a plausible but false temperature spike.
test("Fahrenheit distinguishes absolute readings from changes and Oura deviations", () => {
  for (const name of ["body_temperature", "apple_sleeping_wrist_temperature", "basal_body_temperature", "water_temperature"]) {
    const scale = displayUnit(name, "°C", 1, US);
    assert.equal(scale.unit, "°F");
    near(displayReading(37, scale), 98.6);
    near(displayReading(0, scale), 32);
    near(scale.multiplier, 1.8);
    near(displayReading(37, displayUnit(name, "°C", 1, DEFAULT_UNITS)), 37);
  }
  const deviation = displayUnit("oura_temperature_deviation", "degC", 1, US);
  near(displayReading(-1, deviation), -1.8);
  near(displayReading(0, deviation), 0);
  assert.equal(formatInUnit(100.4, "°F"), "100.4");
});
