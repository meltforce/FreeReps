-- is_cumulative follows cumulativeMetrics in internal/storage/health_metrics.go.
-- The UI and MCP clients read from this column whether a figure is a total.
UPDATE metric_allowlist SET is_cumulative = TRUE, display_label = 'Time in Daylight', display_unit = 'min' WHERE metric_name = 'time_in_daylight';
UPDATE metric_allowlist SET is_cumulative = TRUE, display_label = 'Swimming Strokes', display_unit = 'count' WHERE metric_name = 'swimming_stroke_count';
UPDATE metric_allowlist SET is_cumulative = TRUE, display_label = 'Wheelchair Pushes', display_unit = 'count' WHERE metric_name = 'push_count';
UPDATE metric_allowlist SET is_cumulative = TRUE, display_label = 'Insulin Delivery', display_unit = 'IU' WHERE metric_name = 'insulin_delivery';
UPDATE metric_allowlist SET is_cumulative = TRUE, display_label = 'Falls', display_unit = 'count' WHERE metric_name = 'number_of_times_fallen';
UPDATE metric_allowlist SET is_cumulative = TRUE, display_label = 'Inhaler Usage', display_unit = 'count' WHERE metric_name = 'inhaler_usage';

-- Stored in m and shown in km, like the other distances.
UPDATE metric_allowlist SET is_cumulative = TRUE, display_label = 'Wheelchair Distance', display_unit = 'km', display_multiplier = 0.001 WHERE metric_name = 'distance_wheelchair';
UPDATE metric_allowlist SET is_cumulative = TRUE, display_label = 'Downhill Snow Sports', display_unit = 'km', display_multiplier = 0.001 WHERE metric_name = 'distance_downhill_snow_sports';

-- The ingest converts both to m on write (internal/ingest/health/units.go, same
-- factors); this converts what is stored. The condition names the unit, so a
-- second run finds no rows.
UPDATE health_metrics h
SET qty = h.qty * f.factor,
    min_val = h.min_val * f.factor,
    avg_val = h.avg_val * f.factor,
    max_val = h.max_val * f.factor,
    units = 'm'
FROM (VALUES ('km', 1000::float8), ('mi', 1609.344), ('yd', 0.9144),
             ('ft', 0.3048)) AS f(unit, factor)
WHERE h.metric_name IN ('distance_wheelchair', 'distance_downhill_snow_sports')
  AND h.units = f.unit;
