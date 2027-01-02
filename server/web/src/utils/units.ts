import { distanceKm, formatNumber } from "./format.ts";

/** Units of measure a user picks in Settings. The server stores and serves
 * metric values; everything here is presentation. */
export interface UnitPreferences {
  distance: "km" | "mi";
  swimming: "m" | "yd";
  weight: "kg" | "lb";
  energy: "kcal" | "Cal";
  elevation: "m" | "ft";
  speed: "m/s" | "km/h" | "mph";
  temperature: "°C" | "°F";
}

export const DEFAULT_UNITS: UnitPreferences = {
  distance: "km",
  swimming: "m",
  weight: "kg",
  energy: "kcal",
  elevation: "m",
  speed: "m/s",
  temperature: "°C",
};

const KM_PER_MI = 1.609344;
const M_PER_FT = 0.3048;
const M_PER_YD = 0.9144;
const KG_PER_LB = 0.45359237;

export interface DisplayScale {
  multiplier: number;
  offset?: number;
}

/** Absolute readings can have an offset. Deltas, slopes and standard
 * deviations only use the multiplier, even for an absolute temperature. */
export function displayReading(value: number, scale?: DisplayScale): number {
  return value * (scale?.multiplier ?? 1) + (scale?.offset ?? 0);
}

/**
 * The metric name decides between the two distance settings, because a stride
 * length is stored in m as well. Compound units such as kg/m² stay.
 */
export function displayUnit(
  metricName: string,
  unit: string,
  multiplier: number,
  prefs: UnitPreferences,
): DisplayScale & { unit: string } {
  if ((unit === "°C" || unit === "degC") && prefs.temperature === "°F") {
    return {
      unit: "°F",
      multiplier: multiplier * 1.8,
      offset: metricName === "oura_temperature_deviation" ? 0 : 32,
    };
  }
  if (unit === "m/s" && ["running_speed", "walking_speed", "cycling_speed"].includes(metricName)) {
    const factor = { "m/s": 1, "km/h": 3.6, mph: 3.6 / KM_PER_MI }[prefs.speed];
    return { unit: prefs.speed, multiplier: multiplier * factor };
  }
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
  const keepDecimal = unit === "kg" || unit === "lb" || unit === "°F";
  return formatNumber(value, keepDecimal && v >= 100 && v < 1000 ? 1 : undefined);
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

/** Only elevation is converted here. Other lengths such as stride stay in metres. */
export function workoutElevation(metres: number, prefs: UnitPreferences) {
  return {
    value: formatNumber(prefs.elevation === "ft" ? metres / M_PER_FT : metres),
    unit: prefs.elevation,
  };
}

interface Moved {
  Name: string;
  DurationSec: number;
  Distance: number | null;
  DistanceUnits: string;
}

const M_PER_ROWING_SPLIT = 500;

/**
 * Average pace or speed in the form its workout type is read in, from total
 * time over total distance and independent of the sampled speed series. Running
 * and walking follow the distance setting, swimming the swimming setting,
 * cycling the speed setting. Rowing is always per 500 m, whatever the distance
 * setting: rowing machines show no other split. Other types have none.
 */
export function workoutPace(
  workout: Moved,
  prefs: UnitPreferences,
): { label: string; value: string; unit: string } | null {
  const km = distanceKm(workout.Distance, workout.DistanceUnits);
  if (km == null || km <= 0 || !Number.isFinite(km)) return null;
  const seconds = workout.DurationSec;
  if (!Number.isFinite(seconds) || seconds <= 0) return null;
  const metres = km * 1000;

  const per = (length: number, unit: string) => {
    const s = Math.round((seconds / metres) * length);
    if (s <= 0) return null;
    return {
      label: "Avg pace",
      value: `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`,
      unit: `min/${unit}`,
    };
  };

  if (/^(?:(?:indoor|outdoor|trail) )?(?:run|running|laufen|walk|walking)$/i.test(workout.Name)) {
    return per(prefs.distance === "mi" ? KM_PER_MI * 1000 : 1000, prefs.distance);
  }
  if (isSwim(workout)) {
    return per(prefs.swimming === "yd" ? 100 * M_PER_YD : 100, `100 ${prefs.swimming}`);
  }
  if (/^(?:(?:indoor|outdoor) )?rowing$/i.test(workout.Name)) {
    return per(M_PER_ROWING_SPLIT, "500 m");
  }
  if (/^(?:(?:indoor|outdoor) )?cycling$/i.test(workout.Name)) {
    const { unit, multiplier } = displayUnit("cycling_speed", "m/s", 1, prefs);
    return { label: "Avg speed", value: formatNumber((metres / seconds) * multiplier, 1), unit };
  }
  return null;
}
