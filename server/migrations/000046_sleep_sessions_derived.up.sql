-- derived marks a session computed from sleep stages (BackfillSleepSessions),
-- as opposed to one a source delivered as a whole (Oura, Health Auto Export
-- aggregated). Only derived sessions are recomputed when stages arrive later.
ALTER TABLE sleep_sessions ADD COLUMN derived BOOLEAN NOT NULL DEFAULT false;

-- Sessions derived before this column existed are recognised by the
-- sleep_analysis metric the backfill wrote next to each of them. A date that
-- also carries that metric from another source was overwritten by that source
-- afterwards and stays unmarked.
UPDATE sleep_sessions s
SET derived = true
WHERE EXISTS (
    SELECT 1 FROM health_metrics m
    WHERE m.metric_name = 'sleep_analysis'
      AND m.source = 'FreeReps Backfill'
      AND m.user_id = s.user_id
      AND m.time = (s.date::timestamp + interval '12 hours') AT TIME ZONE 'UTC'
)
AND NOT EXISTS (
    SELECT 1 FROM health_metrics m
    WHERE m.metric_name = 'sleep_analysis'
      AND m.source <> 'FreeReps Backfill'
      AND m.user_id = s.user_id
      AND m.time = (s.date::timestamp + interval '12 hours') AT TIME ZONE 'UTC'
);
