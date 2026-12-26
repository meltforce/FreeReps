import type { NutritionDay } from "../api";

export type NutrientKey = Exclude<keyof NutritionDay, "date">;

/** The mean of the days that have a record; null without one. The current day
 * is left out, because its total is still growing. */
export function averageOfRecorded(
  days: NutritionDay[],
  key: NutrientKey,
  today: string,
): { value: number; count: number } | null {
  const values = days
    .filter((d) => d.date !== today)
    .map((d) => d[key])
    .filter((v): v is number => v != null);
  if (values.length === 0) return null;
  return {
    value: values.reduce((a, v) => a + v, 0) / values.length,
    count: values.length,
  };
}

export function isRecorded(d: NutritionDay): boolean {
  return (
    d.energy_kcal != null ||
    d.protein_g != null ||
    d.carbohydrates_g != null ||
    d.fat_g != null
  );
}

/** Axis ticks from 0 in steps of 1, 2 or 5 times a power of ten, the last one
 * at or above max. */
export function ticksTo(max: number, target = 4): number[] {
  if (!(max > 0)) return [0, 1];
  const raw = max / target;
  const power = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 5, 10].map((f) => f * power).find((s) => s >= raw)!;
  const count = Math.ceil(max / step - 1e-9);
  return Array.from({ length: count + 1 }, (_, i) => i * step);
}
