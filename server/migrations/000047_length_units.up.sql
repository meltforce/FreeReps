-- Walking, running and cycling distance are stored in m and shown in km, height
-- is stored in m and shown in cm, and all three had display_multiplier 1: the
-- UI labelled 8544 m as 8544 km and 1.8 m as 1.8 cm.
UPDATE metric_allowlist SET display_multiplier = 0.001
WHERE metric_name IN ('distance_walking_running', 'distance_cycling');

UPDATE metric_allowlist SET display_multiplier = 100 WHERE metric_name = 'height';

-- Health Auto Export delivers these metrics in the unit its settings name. The
-- ingest converts to m on write (internal/ingest/health/units.go, same
-- factors); this converts what is stored. The condition names the unit, so a
-- second run finds no rows. An unknown unit stays as delivered.
UPDATE health_metrics h
SET qty = h.qty * f.factor,
    min_val = h.min_val * f.factor,
    avg_val = h.avg_val * f.factor,
    max_val = h.max_val * f.factor,
    units = 'm'
FROM (VALUES ('km', 1000::float8), ('mi', 1609.344), ('yd', 0.9144),
             ('ft', 0.3048), ('in', 0.0254), ('cm', 0.01)) AS f(unit, factor)
WHERE h.metric_name IN ('distance_walking_running', 'distance_cycling',
                        'distance_swimming', 'height')
  AND h.units = f.unit;
