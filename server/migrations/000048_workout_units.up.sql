-- Workout energy is stored in kcal. Health Auto Export delivers kJ or kcal
-- depending on its settings, and the training summary adds the values up without
-- reading the unit. The ingest now converts on write
-- (internal/ingest/health/units.go); this converts what is stored. raw_json keeps
-- the delivered value.
UPDATE workouts SET active_energy_burned = active_energy_burned / 4.184, active_energy_units = 'kcal'
WHERE active_energy_units = 'kJ';

UPDATE workouts SET total_energy = total_energy / 4.184, total_energy_units = 'kcal'
WHERE total_energy_units = 'kJ';

-- Elevation has no unit column; the delivered unit survives in raw_json. Reading
-- the value from there as well keeps a second run from converting twice.
UPDATE workouts SET elevation_up = (raw_json->'elevationUp'->>'qty')::float8 * 0.3048
WHERE raw_json->'elevationUp'->>'units' = 'ft'
  AND jsonb_typeof(raw_json->'elevationUp'->'qty') = 'number';

UPDATE workouts SET elevation_down = (raw_json->'elevationDown'->>'qty')::float8 * 0.3048
WHERE raw_json->'elevationDown'->>'units' = 'ft'
  AND jsonb_typeof(raw_json->'elevationDown'->'qty') = 'number';
