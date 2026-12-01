UPDATE metric_allowlist SET is_cumulative = FALSE, display_label = '', display_unit = ''
WHERE metric_name LIKE 'dietary\_%';
