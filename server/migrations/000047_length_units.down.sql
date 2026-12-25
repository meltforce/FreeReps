-- Only the display factors are reversed. After the up migration every row is
-- in m, so the rows it converted cannot be told from those delivered that way.
UPDATE metric_allowlist SET display_multiplier = 1
WHERE metric_name IN ('distance_walking_running', 'distance_cycling', 'height');
