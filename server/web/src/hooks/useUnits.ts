import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { fetchFrontPage, fetchUnits } from "../api";
import { DEFAULT_UNITS, displayUnit, type UnitPreferences } from "../utils/units";

export const UNITS_KEY = ["units"];

export function useUnitsQuery() {
  return useQuery({
    queryKey: UNITS_KEY,
    queryFn: fetchUnits,
    staleTime: 5 * 60 * 1000,
  });
}

/** The user's units of measure, metric until the preference has loaded. */
export function useUnits(): UnitPreferences {
  return useUnitsQuery().data ?? DEFAULT_UNITS;
}

/**
 * The front page payload with unit and multiplier in the user's units. The
 * cached response stays as the server sent it, so a changed preference applies
 * without a new request.
 */
export function useFrontPage(range: string) {
  const units = useUnits();
  const query = useQuery({
    queryKey: ["front-page", range],
    queryFn: () => fetchFrontPage(range),
    staleTime: 60_000,
  });
  const data = useMemo(
    () =>
      query.data && {
        ...query.data,
        metrics: query.data.metrics.map((m) => ({
          ...m,
          ...displayUnit(m.metric_name, m.unit, m.multiplier, units),
        })),
      },
    [query.data, units],
  );
  return { query, data };
}
