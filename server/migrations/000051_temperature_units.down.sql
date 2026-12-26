-- Only the metadata is reversed: converted rows cannot be told from those
-- delivered in °C.
UPDATE metric_allowlist SET display_unit = ''
WHERE metric_name IN ('basal_body_temperature', 'water_temperature');
