import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { fetchNutrition, type NutritionDay } from "../api";
import { HeroCell, MobileStat, Section } from "../components/figures";
import DailyBars, { GAP_FILL } from "../components/nutrition/DailyBars";
import PageHeader from "../components/PageHeader";
import RangeControl from "../components/RangeControl";
import { useIsDesktop } from "../hooks/useMediaQuery";
import { useUnits } from "../hooks/useUnits";
import { formatNumber } from "../utils/format";
import { formatDay, localDay, localTimeZone, shiftDay } from "../utils/localDay";
import {
  averageOfRecorded,
  isRecorded,
  type NutrientKey,
} from "../utils/nutrition";
import { queryMessage, queryState } from "../utils/queryState";
import { displayUnit } from "../utils/units";

const RANGES = ["7d", "30d", "90d"] as const;
type Range = (typeof RANGES)[number];

const RANGE_DAYS: Record<Range, number> = { "7d": 7, "30d": 30, "90d": 90 };

const ISO_DATE = /^\d{4}-\d{2}-\d{2}$/;

interface Nutrient {
  key: NutrientKey;
  label: string;
  unit: string;
}

export default function NutritionPage() {
  const isDesktop = useIsDesktop();
  const units = useUnits();
  const [params, setParams] = useSearchParams();
  const rangeParam = params.get("range") as Range;
  const range = RANGES.includes(rangeParam) ? rangeParam : "30d";

  // ?date= is the day at the top and the last day of the window.
  const tz = localTimeZone();
  const today = localDay(new Date(), tz);
  const dateParam = params.get("date") ?? "";
  const pinned =
    ISO_DATE.test(dateParam) &&
    !Number.isNaN(Date.parse(dateParam)) &&
    dateParam < today;
  const date = pinned ? dateParam : today;
  const start = shiftDay(date, 1 - RANGE_DAYS[range]);

  const query = useQuery({
    queryKey: ["nutrition", start, date, tz],
    queryFn: () => fetchNutrition(start, date, tz),
  });
  const state = queryState(query);
  const message = queryMessage(state, query.error);
  const days = query.data?.days ?? [];

  const nutrients: Nutrient[] = [
    {
      key: "energy_kcal",
      label: "Calories",
      unit: displayUnit("dietary_energy_consumed", "kcal", 1, units).unit,
    },
    { key: "protein_g", label: "Protein", unit: "g" },
    { key: "carbohydrates_g", label: "Carbohydrates", unit: "g" },
    { key: "fat_g", label: "Fat", unit: "g" },
  ];

  const setParam = (key: string, value: string | null) => {
    const p = new URLSearchParams(params);
    if (value) p.set(key, value);
    else p.delete(key);
    setParams(p, { replace: true });
  };
  const setDate = (next: string) =>
    setParam("date", ISO_DATE.test(next) && next < today ? next : null);

  const dayNav = (
    <DayNav
      value={date}
      max={today}
      onOlder={() => setDate(shiftDay(date, -1))}
      onNewer={pinned ? () => setDate(shiftDay(date, 1)) : undefined}
      onPick={setDate}
    />
  );

  return (
    <>
      <PageHeader
        kicker={`${pinned ? "" : "Today — "}${formatDay(date, {
          weekday: "long",
          day: "numeric",
          month: "long",
        })}`}
        title="Nutrition"
        actions={
          <>
            {isDesktop ? dayNav : null}
            <RangeControl
              options={RANGES}
              value={range}
              onChange={(next) => setParam("range", next)}
              name="nutrition-range"
            />
          </>
        }
      />
      {isDesktop ? null : (
        <div className="page-x" style={{ paddingBottom: 14 }}>
          {dayNav}
        </div>
      )}

      {message ? (
        <p
          className="page-x"
          style={{ color: "var(--color-neutral-600)", fontSize: 13 }}
        >
          {message}
        </p>
      ) : state === "loading" ? (
        <div
          className="page-x"
          style={{ borderTop: "2px solid var(--color-text)", paddingTop: 24 }}
        >
          <span className="skel" style={{ width: 180, height: 44 }} />
        </div>
      ) : (
        <>
          <DayFigures
            days={days}
            date={date}
            today={today}
            nutrients={nutrients}
            isDesktop={isDesktop}
          />
          {days.some(isRecorded) ? (
            <>
              <History days={days} nutrients={nutrients} isDesktop={isDesktop} />
              <DayTable days={days} nutrients={nutrients} isDesktop={isDesktop} />
            </>
          ) : (
            <p
              className="page-x"
              style={{
                color: "var(--color-neutral-600)",
                fontSize: 13,
                paddingTop: 20,
              }}
            >
              No calories or macronutrients recorded in these {days.length} days.
            </p>
          )}
        </>
      )}
    </>
  );
}

function DayNav({
  value,
  max,
  onOlder,
  onNewer,
  onPick,
}: {
  value: string;
  max: string;
  onOlder: () => void;
  /** Absent on the current day. */
  onNewer?: () => void;
  onPick: (iso: string) => void;
}) {
  return (
    <span style={{ display: "inline-flex", alignItems: "center", gap: 6 }}>
      <button
        type="button"
        className="btn btn-secondary"
        aria-label="Previous day"
        title="Previous day"
        onClick={onOlder}
      >
        ←
      </button>
      <input
        className="input num"
        style={{ width: 150 }}
        type="date"
        aria-label="Day"
        value={value}
        max={max}
        onChange={(e) => onPick(e.target.value)}
      />
      <button
        type="button"
        className="btn btn-secondary"
        aria-label="Next day"
        title="Next day"
        disabled={!onNewer}
        onClick={onNewer}
      >
        →
      </button>
    </span>
  );
}

/** The totals of the chosen day, each against the average of the window. */
function DayFigures({
  days,
  date,
  today,
  nutrients,
  isDesktop,
}: {
  days: NutritionDay[];
  date: string;
  today: string;
  nutrients: Nutrient[];
  isDesktop: boolean;
}) {
  const day = days.find((d) => d.date === date);

  return (
    <div
      data-testid="day-figures"
      style={{
        display: "grid",
        gridTemplateColumns: `repeat(${isDesktop ? 4 : 2}, 1fr)`,
        borderTop: "2px solid var(--color-text)",
        borderBottom: "2px solid var(--color-text)",
      }}
    >
      {nutrients.map((n) => {
        const value = day?.[n.key];
        const average = averageOfRecorded(days, n.key, today);
        if (!isDesktop) {
          return (
            <MobileStat
              key={n.key}
              label={n.label}
              value={
                value != null ? (
                  <WithUnit value={value} unit={n.unit} />
                ) : (
                  <NotRecorded size={15} />
                )
              }
              meta={
                average
                  ? `Average ${formatNumber(average.value, 0)} ${n.unit} · ${average.count} ${average.count === 1 ? "day" : "days"}`
                  : "No average"
              }
            />
          );
        }
        return (
          <HeroCell
            key={n.key}
            label={n.label}
            value={
              value != null ? (
                <WithUnit value={value} unit={n.unit} />
              ) : (
                <NotRecorded size={22} />
              )
            }
            meta={
              average
                ? `${formatNumber(average.value, 0)} ${n.unit} on average over ${average.count} recorded ${average.count === 1 ? "day" : "days"}`
                : "No average in this window"
            }
          />
        );
      })}
    </div>
  );
}

function WithUnit({ value, unit }: { value: number; unit: string }) {
  return (
    <>
      {formatNumber(value, 0)}
      <span
        style={{
          font: "500 13px var(--font-body)",
          letterSpacing: 0,
          color: "var(--color-neutral-600)",
          marginLeft: 5,
        }}
      >
        {unit}
      </span>
    </>
  );
}

/** Words, not a dash or a 0: the day may have been full of meals. */
function NotRecorded({ size }: { size: number }) {
  return (
    <span
      style={{
        fontSize: size,
        fontWeight: 500,
        letterSpacing: 0,
        color: "var(--color-neutral-600)",
      }}
    >
      Not recorded
    </span>
  );
}

function History({
  days,
  nutrients,
  isDesktop,
}: {
  days: NutritionDay[];
  nutrients: Nutrient[];
  isDesktop: boolean;
}) {
  const [energy, ...macros] = nutrients;
  const series = (key: NutrientKey) =>
    days.map((d) => ({ date: d.date, value: d[key] }));
  // One scale for the three, so that their bars compare.
  const macroMax = Math.max(
    0,
    ...macros.flatMap((n) => days.map((d) => d[n.key] ?? 0)),
  );

  return (
    <Section
      title={`${days.length} days`}
      aside={
        <span style={{ display: "inline-flex", alignItems: "center", gap: 7 }}>
          <span
            style={{ width: 16, height: 12, background: GAP_FILL }}
          />
          Not recorded
        </span>
      }
    >
      <DailyBars
        label={energy.label}
        unit={energy.unit}
        height={isDesktop ? 220 : 160}
        values={series(energy.key)}
      />
      <div
        style={{
          display: "grid",
          gridTemplateColumns: isDesktop ? "repeat(3, minmax(0, 1fr))" : "minmax(0, 1fr)",
          gap: isDesktop ? 28 : 24,
          marginTop: 30,
        }}
      >
        {macros.map((n) => (
          <DailyBars
            key={n.key}
            label={n.label}
            unit={n.unit}
            height={120}
            values={series(n.key)}
            max={macroMax}
          />
        ))}
      </div>
    </Section>
  );
}

function DayTable({
  days,
  nutrients,
  isDesktop,
}: {
  days: NutritionDay[];
  nutrients: Nutrient[];
  isDesktop: boolean;
}) {
  // Five columns fit the phone only without the wide cell padding.
  const cell = isDesktop ? undefined : { paddingLeft: 4, paddingRight: 4 };
  const last = isDesktop ? undefined : { paddingLeft: 4 };
  const muted = { color: "var(--color-neutral-600)", fontWeight: 400 };

  return (
    <table className="table num" style={{ borderTop: "2px solid var(--color-text)" }}>
      <thead>
        <tr>
          <th>Day</th>
          {nutrients.map((n, i) => (
            <th
              key={n.key}
              style={{
                textAlign: "right",
                ...(i === nutrients.length - 1 ? last : cell),
                ...(isDesktop ? null : { letterSpacing: "0.04em" }),
              }}
            >
              {isDesktop || n.key !== "carbohydrates_g" ? n.label : "Carbs"}{" "}
              <span style={{ textTransform: "none" }}>({n.unit})</span>
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {[...days].reverse().map((d) => (
          <tr key={d.date} data-day={d.date}>
            <td style={{ fontWeight: 500, whiteSpace: "nowrap" }}>
              {formatDay(d.date, {
                weekday: isDesktop ? "short" : undefined,
                day: "numeric",
                month: "short",
              })}
            </td>
            {isRecorded(d) ? (
              nutrients.map((n, i) => {
                const value = d[n.key];
                return (
                  <td
                    key={n.key}
                    style={{
                      textAlign: "right",
                      ...(i === nutrients.length - 1 ? last : cell),
                      ...(value == null ? muted : null),
                    }}
                  >
                    {value != null ? (
                      formatNumber(value, 0)
                    ) : isDesktop ? (
                      "Not recorded"
                    ) : (
                      <span role="img" aria-label="Not recorded">
                        –
                      </span>
                    )}
                  </td>
                );
              })
            ) : (
              <td colSpan={nutrients.length} style={{ textAlign: "right", ...muted }}>
                Not recorded
              </td>
            )}
          </tr>
        ))}
      </tbody>
    </table>
  );
}
