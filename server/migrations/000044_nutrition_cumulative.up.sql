-- Nutrition is an amount consumed, so a day's figure is the sum of its rows.
-- is_cumulative labels it "Total" and reports today's sum as the latest value;
-- the aggregation itself follows cumulativeMetrics in internal/storage.
UPDATE metric_allowlist SET is_cumulative = TRUE WHERE metric_name LIKE 'dietary\_%';

-- Labels and units for the types the iOS app sends. Every mass is stored in g.
UPDATE metric_allowlist SET display_label = 'Energy Consumed', display_unit = 'kcal' WHERE metric_name = 'dietary_energy_consumed';
UPDATE metric_allowlist SET display_label = 'Protein', display_unit = 'g' WHERE metric_name = 'dietary_protein';
UPDATE metric_allowlist SET display_label = 'Carbohydrates', display_unit = 'g' WHERE metric_name = 'dietary_carbohydrates';
UPDATE metric_allowlist SET display_label = 'Sugar', display_unit = 'g' WHERE metric_name = 'dietary_sugar';
UPDATE metric_allowlist SET display_label = 'Fiber', display_unit = 'g' WHERE metric_name = 'dietary_fiber';
UPDATE metric_allowlist SET display_label = 'Total Fat', display_unit = 'g' WHERE metric_name = 'dietary_fat_total';
UPDATE metric_allowlist SET display_label = 'Saturated Fat', display_unit = 'g' WHERE metric_name = 'dietary_fat_saturated';
UPDATE metric_allowlist SET display_label = 'Monounsaturated Fat', display_unit = 'g' WHERE metric_name = 'dietary_fat_monounsaturated';
UPDATE metric_allowlist SET display_label = 'Polyunsaturated Fat', display_unit = 'g' WHERE metric_name = 'dietary_fat_polyunsaturated';
UPDATE metric_allowlist SET display_label = 'Cholesterol', display_unit = 'g' WHERE metric_name = 'dietary_cholesterol';
UPDATE metric_allowlist SET display_label = 'Sodium', display_unit = 'g' WHERE metric_name = 'dietary_sodium';
UPDATE metric_allowlist SET display_label = 'Potassium', display_unit = 'g' WHERE metric_name = 'dietary_potassium';
UPDATE metric_allowlist SET display_label = 'Calcium', display_unit = 'g' WHERE metric_name = 'dietary_calcium';
UPDATE metric_allowlist SET display_label = 'Iron', display_unit = 'g' WHERE metric_name = 'dietary_iron';
UPDATE metric_allowlist SET display_label = 'Magnesium', display_unit = 'g' WHERE metric_name = 'dietary_magnesium';
UPDATE metric_allowlist SET display_label = 'Zinc', display_unit = 'g' WHERE metric_name = 'dietary_zinc';
UPDATE metric_allowlist SET display_label = 'Vitamin C', display_unit = 'g' WHERE metric_name = 'dietary_vitamin_c';
UPDATE metric_allowlist SET display_label = 'Vitamin D', display_unit = 'g' WHERE metric_name = 'dietary_vitamin_d';
UPDATE metric_allowlist SET display_label = 'Caffeine', display_unit = 'g' WHERE metric_name = 'dietary_caffeine';
UPDATE metric_allowlist SET display_label = 'Water', display_unit = 'L' WHERE metric_name = 'dietary_water';
