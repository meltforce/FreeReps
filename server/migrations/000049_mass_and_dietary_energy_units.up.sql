-- The ingest stores body mass in kg and dietary energy in kcal
-- (internal/ingest/health/units.go); this converts rows Health Auto Export
-- delivered in another unit. The dashboard scales kg to lb, so a stored lb value
-- would be scaled twice.
UPDATE health_metrics
SET qty = qty * 0.45359237, min_val = min_val * 0.45359237,
    avg_val = avg_val * 0.45359237, max_val = max_val * 0.45359237, units = 'kg'
WHERE metric_name IN ('weight_body_mass', 'lean_body_mass') AND units IN ('lb', 'lbs');

UPDATE health_metrics
SET qty = qty / 4.184, min_val = min_val / 4.184,
    avg_val = avg_val / 4.184, max_val = max_val / 4.184, units = 'kcal'
WHERE metric_name = 'dietary_energy_consumed' AND units = 'kJ';
