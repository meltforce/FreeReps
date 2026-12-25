-- Only the metadata is reversed. After the up migration every distance row is
-- in m, so the rows it converted cannot be told from those delivered that way.
UPDATE metric_allowlist SET is_cumulative = FALSE, display_label = '' WHERE metric_name = 'time_in_daylight';
UPDATE metric_allowlist SET is_cumulative = FALSE, display_label = '', display_unit = '', display_multiplier = 1
WHERE metric_name IN ('swimming_stroke_count', 'push_count', 'insulin_delivery',
                      'number_of_times_fallen', 'inhaler_usage',
                      'distance_wheelchair', 'distance_downhill_snow_sports');
