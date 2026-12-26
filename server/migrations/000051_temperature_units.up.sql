-- Both were on the allowlist without a display unit, so the dashboard showed a
-- bare number and the °C/°F setting had no unit to convert from.
UPDATE metric_allowlist SET display_unit = '°C'
WHERE metric_name IN ('basal_body_temperature', 'water_temperature');

-- The ingest stores temperatures in °C (internal/ingest/health/units.go); this
-- converts the rows Health Auto Export delivered in degF. The condition names
-- the unit, so a second run finds no rows. The previous build labels body and
-- wrist temperature °C whatever is stored and shows no unit for the other two,
-- so converted rows do not mislead it after a rollback.
UPDATE health_metrics
SET qty = (qty - 32) / 1.8, min_val = (min_val - 32) / 1.8,
    avg_val = (avg_val - 32) / 1.8, max_val = (max_val - 32) / 1.8, units = '°C'
WHERE metric_name IN ('body_temperature', 'basal_body_temperature',
                      'apple_sleeping_wrist_temperature', 'water_temperature')
  AND units IN ('degF', '°F');
