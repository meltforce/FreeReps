import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { fetchMaxHeartRate, fetchWorkoutDetail } from "../api";
import PageHeader from "../components/PageHeader";
import HRTimelineChart from "../components/workouts/HRTimelineChart";
import HRZoneBars from "../components/workouts/HRZoneBars";
import RouteMap from "../components/workouts/RouteMap";
import WorkoutSets from "../components/workouts/WorkoutSets";
import { getWorkoutDisplayName } from "../components/workouts/workoutNames";
import { useIsDesktop } from "../hooks/useMediaQuery";
import { useUnits } from "../hooks/useUnits";
import {
  distanceKm,
  energyKcal,
  formatDuration,
  formatNumber,
} from "../utils/format";
import { workoutPace, workoutDistance, workoutElevation } from "../utils/units";

export default function WorkoutDetailPage() {
  const { id } = useParams<{ id: string }>();
  const isDesktop = useIsDesktop();
  const units = useUnits();
  const { data: w, isLoading, error } = useQuery({
    queryKey: ["workout", id],
    queryFn: () => fetchWorkoutDetail(id!),
    enabled: !!id,
  });
  // The same edges the workout list colours its bars with. Without them the
  // zones were fractions of this session's own peak, which puts an easy run
  // in the top zones.
  const zonesQuery = useQuery({
    queryKey: ["max-heart-rate"],
    queryFn: fetchMaxHeartRate,
  });
  const zoneEdges = zonesQuery.data?.zone_edges;

  if (isLoading) {
    return (
      <div className="page-x" style={{ paddingTop: 22 }}>
        <span className="skel" style={{ width: 220, height: 34 }} />
      </div>
    );
  }

  if (!w || error) {
    return (
      <>
        <PageHeader kicker="Workout" title="Not found" />
        <p
          className="page-x"
          style={{ color: "var(--color-neutral-600)", fontSize: 13 }}
        >
          This workout is no longer in the database.
        </p>
      </>
    );
  }

  const hasHR = w.HeartRateData && w.HeartRateData.length > 0;
  const hasRoute = w.RouteData && w.RouteData.length > 0;

  const stats: { label: string; value: string; unit?: string }[] = [
    { label: "Duration", value: formatDuration(w.DurationSec) },
  ];
  if (w.ActiveEnergyBurned != null) {
    stats.push({
      label: "Active energy",
      value: formatNumber(energyKcal(w.ActiveEnergyBurned, w.ActiveEnergyUnits)),
      unit: units.energy,
    });
  }
  if (w.AvgHeartRate != null) {
    stats.push({
      label: "Avg HR",
      value: formatNumber(w.AvgHeartRate),
      unit: "bpm",
    });
  }
  if (w.MaxHeartRate != null) {
    stats.push({
      label: "Max HR",
      value: formatNumber(w.MaxHeartRate),
      unit: "bpm",
    });
  }
  const distance = w.Distance ? workoutDistance(w, units) : null;
  if (distance) stats.push({ label: "Distance", ...distance });
  const pace = workoutPace(w, units);
  if (pace) stats.push(pace);
  if (w.ElevationUp != null && w.ElevationUp > 0) {
    stats.push({ label: "Elevation", ...workoutElevation(w.ElevationUp, units) });
  }

  const form = w.RunningForm;
  if (form?.Power != null) stats.push({ label: "Avg power", value: formatNumber(form.Power, 0), unit: "W" });
  if (form?.StrideLength != null) stats.push({ label: "Stride length", value: formatNumber(form.StrideLength, 2), unit: "m" });
  if (form?.GroundContactTime != null) stats.push({ label: "Ground contact", value: formatNumber(form.GroundContactTime, 0), unit: "ms" });
  if (form?.VerticalOscillation != null) stats.push({ label: "Vertical osc.", value: formatNumber(form.VerticalOscillation, 1), unit: "cm" });

  // Seven figures (a run with heart rate and elevation) do not fit one row at
  // 44px. Four columns split them 4 + 3, and the last figure takes the cells
  // left over, so no row ends in a gap.
  const columns = !isDesktop ? 2 : stats.length > 6 ? 4 : stats.length;
  const lastSpan = columns - ((stats.length - 1) % columns);

  return (
    <>
      <PageHeader
        kicker={new Date(w.StartTime).toLocaleDateString("en-GB", {
          weekday: "long",
          day: "numeric",
          month: "long",
          year: "numeric",
          hour: "2-digit",
          minute: "2-digit",
          hour12: false,
        })}
        title={getWorkoutDisplayName(w)}
        actions={
          <Link to="/workouts" className="btn btn-secondary" style={{ fontSize: 12 }}>
            ← Workouts
          </Link>
        }
      />

      <div
        style={{
          display: "grid",
          gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))`,
          borderTop: "2px solid var(--color-text)",
          borderBottom: "2px solid var(--color-text)",
        }}
      >
        {stats.map((s, i) => (
          <div
            key={s.label}
            className="page-x"
            style={{
              paddingTop: isDesktop ? 24 : 14,
              paddingBottom: isDesktop ? 22 : 14,
              borderRight: "1px solid var(--color-divider)",
              borderTop: i >= columns ? "1px solid var(--color-divider)" : undefined,
              gridColumn: i === stats.length - 1 ? `span ${lastSpan}` : undefined,
            }}
          >
            <div className="kick">{s.label}</div>
            <div
              className="num"
              style={{
                font: `800 ${isDesktop ? "clamp(24px, 3vw, 44px)" : "26px"}/1 var(--font-heading)`,
                letterSpacing: "-0.035em",
                marginTop: isDesktop ? 14 : 8,
              }}
            >
              {s.value}
              {s.unit ? (
                <span
                  style={{
                    font: `500 ${isDesktop ? 14 : 11}px var(--font-body)`,
                    color: "var(--color-neutral-600)",
                    marginLeft: 5,
                    whiteSpace: "nowrap",
                    display: "inline-block",
                  }}
                >
                  {s.unit}
                </span>
              ) : null}
            </div>
          </div>
        ))}
      </div>

      <div className="page-x" style={{ paddingTop: 26, paddingBottom: 40 }}>
        <WorkoutSets
          workoutId={id!}
          workoutName={w.Name}
          alphaSessionName={w.alpha_session_name}
        />

        {hasHR ? <HRTimelineChart hrData={w.HeartRateData!} samples={w.HeartRateSamples} zoneEdges={zoneEdges} /> : null}
        {hasHR ? <HRZoneBars hrData={w.HeartRateData!} zoneEdges={zoneEdges} /> : null}

        {/* Hidden for indoor or zero-distance workouts: there is no track. */}
        {hasRoute && !w.IsIndoor && (distanceKm(w.Distance, w.DistanceUnits) ?? 0) > 0.1 ? (
          <RouteMap route={w.RouteData!} />
        ) : null}
      </div>
    </>
  );
}
