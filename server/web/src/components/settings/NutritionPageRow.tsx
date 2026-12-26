import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { saveNutritionPage } from "../../api";
import { NUTRITION_PAGE_KEY, useNutritionPage } from "../../hooks/useNutritionPage";
import { Row } from "./parts";

/** Hides the nutrition page, saved per user on the server. */
export default function NutritionPageRow() {
  const queryClient = useQueryClient();
  const { preference, hasData } = useNutritionPage();
  const visible = preference.data?.visible;
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function pick(next: boolean) {
    setSaving(true);
    setError(null);
    try {
      await saveNutritionPage(next);
      await queryClient.cancelQueries({ queryKey: NUTRITION_PAGE_KEY });
      queryClient.setQueryData(NUTRITION_PAGE_KEY, { visible: next });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Save failed");
    } finally {
      setSaving(false);
    }
  }

  return (
    <Row label="Nutrition page">
      <span className="seg" role="radiogroup" aria-label="Nutrition page">
        {[true, false].map((option) => (
          <label key={String(option)} className="seg-opt">
            <input
              type="radio"
              name="nutrition-page"
              checked={visible === option}
              disabled={saving || visible === undefined}
              onChange={() => pick(option)}
            />
            {option ? "Show" : "Hide"}
          </label>
        ))}
      </span>
      <p
        style={{
          font: "400 12px var(--font-body)",
          color:
            error || preference.isError
              ? "var(--color-negative-700)"
              : "var(--color-neutral-600)",
          margin: "8px 0 0",
        }}
      >
        {error ??
          (preference.isError
            ? "The stored choice could not be loaded. Reload the page to change it."
            : hasData
              ? "Hiding it removes the page from the navigation. The data stays."
              : "No calories or macronutrients are stored yet, so the page is not listed. It appears with the first entry.")}
      </p>
    </Row>
  );
}
