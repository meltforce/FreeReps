-- Both were on the allowlist without a display unit, so the dashboard showed a
-- bare number and the °C/°F setting had no unit to convert from.
--
-- Health Auto Export delivers temperatures in the unit of the device region and
-- the ingest stores them as delivered. Where Fahrenheit rows are stored the
-- label says so: °C on them would be wrong and would convert them twice.
UPDATE metric_allowlist a
SET display_unit = CASE WHEN EXISTS (
        SELECT 1 FROM health_metrics h
        WHERE h.metric_name = a.metric_name AND h.units IN ('degF', '°F')
    ) THEN '°F' ELSE '°C' END
WHERE a.metric_name IN ('basal_body_temperature', 'water_temperature');
