import { distanceKm, formatNumber } from "./format.ts";

/** Units of measure a user picks in Settings. The server stores and serves
 * metric values; everything here is presentation. */
export interface UnitPreferences {
  distance: "km" | "mi";
  swimming: "m" | "yd";
  weight: "kg" | "lb";
  energy: "kcal" | "Cal";
}

export const DEFAULT_UNITS: UnitPreferences = {
  distance: "km",
  swimming: "m",
  weight: "kg",
  energy: "kcal",
};

const KM_PER_MI = 1.609344;
const M_PER_YD = 0.9144;
const KG_PER_LB = 0.45359237;

/**
 * The unit and multiplier a metric is shown with. Every conversion is a pure
 * factor, so readings, differences, slopes and deviations share it. A
 * temperature setting would not fit here: °F needs an offset that must not
 * reach differences.
 *
 * The metric name decides between the two distance settings, because a stride
 * length is stored in m as well. Compound units such as kg/m² stay.
 */
export function displayUnit(
  metricName: string,
  unit: string,
  multiplier: number,
  prefs: UnitPreferences,
): { unit: string; multiplier: number } {
  if (unit === "km" && prefs.distance === "mi") {
    return { unit: "mi", multiplier: multiplier / KM_PER_MI };
  }
  if (metricName === "distance_swimming" && unit === "m" && prefs.swimming === "yd") {
    return { unit: "yd", multiplier: multiplier / M_PER_YD };
  }
  if (unit === "kg" && prefs.weight === "lb") {
    return { unit: "lb", multiplier: multiplier / KG_PER_LB };
  }
  // A Calorie with a capital C is one kcal: only the label changes.
  if (unit === "kcal") return { unit: prefs.energy, multiplier };
  return { unit, multiplier };
}

/**
 * Formats a value already in its display unit. formatNumber drops the decimal
 * from 100 upwards, which for a body weight in lb hides changes of 0.1.
 */
export function formatInUnit(value: number, unit: string): string {
  const v = Math.abs(value);
  const weight = unit === "kg" || unit === "lb";
  return formatNumber(value, weight && v >= 100 && v < 1000 ? 1 : undefined);
}

/**
 * An axis label with as many decimals as the step between two ticks needs, so
 * a narrow range does not repeat a label.
 */
export function formatTick(value: number, step: number): string {
  if (!(step > 0)) return formatNumber(value);
  const digits = Math.min(3, Math.max(0, Math.ceil(-Math.log10(step / 2))));
  return formatNumber(value, digits);
}

export function isSwim(workout: { Name: string }): boolean {
  return /swim/i.test(workout.Name);
}

/** A workout's distance in the unit its type is shown in; null without one. */
export function workoutDistance(
  workout: { Name: string; Distance: number | null; DistanceUnits: string },
  prefs: UnitPreferences,
): { value: string; unit: string } | null {
  const km = distanceKm(workout.Distance, workout.DistanceUnits);
  if (km == null) return null;
  if (isSwim(workout)) {
    const m = km * 1000;
    return {
      value: formatNumber(prefs.swimming === "yd" ? m / M_PER_YD : m, 0),
      unit: prefs.swimming,
    };
  }
  const v = prefs.distance === "mi" ? km / KM_PER_MI : km;
  return { value: formatNumber(v, v < 10 ? 2 : 1), unit: prefs.distance };
}

/** "102.1 kg" or "225.0 lb". */
export function formatWeight(kg: number, prefs: UnitPreferences): string {
  const v = prefs.weight === "lb" ? kg / KG_PER_LB : kg;
  return `${v.toFixed(1)} ${prefs.weight}`;
}

/** "Weight (lb)" for axis labels and CSV headers. */
export function withUnit(label: string, unit: string | undefined): string {
  return unit ? `${label} (${unit})` : label;
}
