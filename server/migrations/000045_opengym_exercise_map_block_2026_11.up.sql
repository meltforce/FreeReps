-- Map rows for the openGym catalogue ids of Block 2026-11 that 000040 did not
-- seed: four ids logged between 2026-11-24 and 2026-12-05, and 0841, which is
-- in a current routine. Table and reasoning in server/specs/opengym-api.md.
--
-- 2987 maps to Chin Up (Weighted), as 1326 does: its sets carry added load.
INSERT INTO exercise_name_map (source, source_key, exercise_template_id, note)
SELECT 'openGym', v.id, v.template_id, ''
FROM (VALUES
    ('0596', '78683336'),  -- lever seated fly → Chest Fly (Machine)
    ('0841', '729237D1'),  -- weighted pull-up → Pull Up (Weighted)
    ('1581', 'C284D923'),  -- bodyweight rear lunge → Reverse Lunge
    ('2130', 'B2398CD1'),  -- weighted decline crunch → Decline Crunch (Weighted)
    ('2987', '023943F1')   -- weighted close grip chin-up on dip cage → Chin Up (Weighted)
) AS v(id, template_id)
WHERE EXISTS (SELECT 1 FROM exercise_templates t WHERE t.id = v.template_id)
ON CONFLICT (source, source_key) DO NOTHING;

-- The stored sets of these ids keep the name and body-weight flag the mapper
-- wrote without a map row. Forgetting the (rev, wid) pair makes the next cycle
-- read the state although openGym has not changed it; the cycle rewrites each
-- workout whose mapped rows now differ from the stored hash, and no other.
DELETE FROM opengym_sync_state;
