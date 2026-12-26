-- Both were on the allowlist without a display unit, so the dashboard showed a
-- bare number and the °C/°F setting had no unit to convert from. The ingest
-- stores temperatures in °C (internal/ingest/health/units.go). Rows stored in
-- degF before that are left alone, because rescaling them is not additive.
UPDATE metric_allowlist SET display_unit = '°C'
WHERE metric_name IN ('basal_body_temperature', 'water_temperature');
