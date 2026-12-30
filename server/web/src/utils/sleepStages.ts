import type { SleepSession, SleepStage } from "../api";

/** Hours per stage of one night. */
export interface StageTotals {
  Deep: number;
  Core: number;
  REM: number;
  Awake: number;
}

/** The stage segments that start within the session's sleep period. */
export function stagesForSession(
  stages: SleepStage[],
  session: SleepSession,
): SleepStage[] {
  const from = new Date(session.SleepStart).getTime();
  const to = new Date(session.SleepEnd).getTime();
  return stages.filter((s) => {
    const t = new Date(s.StartTime).getTime();
    return t >= from && t < to;
  });
}

/**
 * Whether the segments say when the night was in which sleep stage. A source
 * that knows no stages still delivers "Asleep", "Awake" and "In Bed".
 */
export function hasStageCourse(stages: SleepStage[]): boolean {
  return stages.some(
    (s) => s.Stage === "Deep" || s.Stage === "Core" || s.Stage === "REM",
  );
}

/**
 * Hours per stage: summed from the segments, or the session's own figures when
 * no segment carries a sleep stage. A session holds no awake time, so Awake
 * comes from the segments in both cases.
 */
export function stageTotals(
  stages: SleepStage[],
  session: SleepSession | null,
): StageTotals {
  const totals: StageTotals = { Deep: 0, Core: 0, REM: 0, Awake: 0 };
  for (const s of stages) {
    if (s.Stage in totals) {
      totals[s.Stage as keyof StageTotals] += s.DurationHr;
    }
  }
  if (session && !hasStageCourse(stages)) {
    totals.Deep = session.Deep;
    totals.Core = session.Core;
    totals.REM = session.REM;
  }
  return totals;
}
