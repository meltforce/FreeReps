-- Both were on the allowlist without a display unit, so the dashboard showed a
-- bare number and the °C/°F setting had no unit to convert from. The ingest
-- stores temperatures in °C (internal/ingest/health/units.go).
--
-- Rows stored before that can be in degF. Rescaling them is not additive, and a
-- °C label on them would be wrong, so a metric that has any stays without a
-- unit, as before.
UPDATE metric_allowlist a SET display_unit = '°C'
WHERE a.metric_name IN ('basal_body_temperature', 'water_temperature')
  AND NOT EXISTS (
      SELECT 1 FROM health_metrics h
      WHERE h.metric_name = a.metric_name AND h.units NOT IN ('degC', '°C')
  );
