import { useQuery } from "@tanstack/react-query";
import { fetchNutritionPage } from "../api";
import { useAvailableMetrics } from "./useMetrics";

export const NUTRITION_PAGE_KEY = ["nutrition-page"];

/* What the page shows. Caffeine or water alone would lead to an empty page. */
const PAGE_METRICS = [
  "dietary_energy_consumed",
  "dietary_protein",
  "dietary_carbohydrates",
  "dietary_fat_total",
];

/**
 * Whether the navigation lists the nutrition page: there is data for it and
 * the user has not hidden it in Settings.
 */
export function useNutritionPage() {
  const { lookup } = useAvailableMetrics();
  const preference = useQuery({
    queryKey: NUTRITION_PAGE_KEY,
    queryFn: fetchNutritionPage,
    staleTime: 5 * 60 * 1000,
  });
  const hasData = PAGE_METRICS.some((name) => lookup.has(name));
  return {
    preference,
    hasData,
    listed: hasData && preference.data?.visible === true,
  };
}
