import assert from "node:assert/strict";
import { test } from "node:test";

import type { SleepSession, SleepStage } from "../src/api.ts";
import {
  hasStageCourse,
  stagesForSession,
  stageTotals,
} from "../src/utils/sleepStages.ts";

const session = {
  Date: "2026-03-02T00:00:00Z",
  TotalSleep: 7,
  Deep: 1.5,
  Core: 3.5,
  REM: 2,
  SleepStart: "2026-03-01T23:00:00Z",
  SleepEnd: "2026-03-02T06:30:00Z",
} as SleepSession;

function segment(Stage: string, start: string, end: string): SleepStage {
  return {
    Stage,
    StartTime: start,
    EndTime: end,
    DurationHr: (Date.parse(end) - Date.parse(start)) / 3600000,
  } as SleepStage;
}

/**
 * Catches a night whose source reports stages only as totals being shown with
 * 0:00 Deep, REM and Core, and its recorded awake time being lost.
 */
test("a night without staged segments takes the session's stage totals", () => {
  const night = [
    segment("Asleep", "2026-03-01T23:00:00Z", "2026-03-02T02:00:00Z"),
    segment("Awake", "2026-03-02T02:00:00Z", "2026-03-02T02:30:00Z"),
    segment("Asleep", "2026-03-02T02:30:00Z", "2026-03-02T06:30:00Z"),
  ];
  assert.equal(hasStageCourse(night), false);
  assert.deepEqual(stageTotals(night, session), {
    Deep: 1.5,
    Core: 3.5,
    REM: 2,
    Awake: 0.5,
  });
  assert.deepEqual(stageTotals([], session), {
    Deep: 1.5,
    Core: 3.5,
    REM: 2,
    Awake: 0,
  });
});

/**
 * Catches the session's figures replacing or adding to the segments of a night
 * that has them, which would change every Apple Watch and Oura night.
 */
test("a night with staged segments is summed from them", () => {
  const night = [
    segment("Core", "2026-03-01T23:00:00Z", "2026-03-02T01:00:00Z"),
    segment("Deep", "2026-03-02T01:00:00Z", "2026-03-02T02:00:00Z"),
  ];
  assert.equal(hasStageCourse(night), true);
  assert.deepEqual(stageTotals(night, session), {
    Deep: 1,
    Core: 2,
    REM: 0,
    Awake: 0,
  });
});

/** Catches segments of a neighbouring night counting towards this one. */
test("only segments starting within the sleep period belong to the night", () => {
  const inside = segment("Core", "2026-03-01T23:00:00Z", "2026-03-02T01:00:00Z");
  const after = segment("Core", "2026-03-02T06:30:00Z", "2026-03-02T07:00:00Z");
  assert.deepEqual(stagesForSession([inside, after], session), [inside]);
});
