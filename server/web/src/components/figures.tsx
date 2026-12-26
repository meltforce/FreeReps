import type { ReactNode } from "react";

/** A titled block under a 2px rule, shared by the Sleep and Nutrition pages. */
export function Section({
  title,
  aside,
  children,
}: {
  title: string;
  aside?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div style={{ borderTop: "2px solid var(--color-text)", marginTop: 26 }}>
      <div
        className="flex items-baseline justify-between gap-5 page-x"
        style={{ paddingTop: 20, paddingBottom: 16 }}
      >
        <h2 style={{ fontSize: 19, fontWeight: 700 }}>{title}</h2>
        {aside ? (
          <span
            style={{
              font: "400 12px var(--font-body)",
              color: "var(--color-neutral-600)",
            }}
          >
            {aside}
          </span>
        ) : null}
      </div>
      <div className="page-x" style={{ paddingBottom: 30 }}>
        {children}
      </div>
    </div>
  );
}

/** One figure of the strip at the top of a page. */
export function HeroCell({
  label,
  value,
  meta,
}: {
  label: string;
  value: ReactNode;
  meta: ReactNode;
}) {
  return (
    <div
      className="page-x"
      style={{
        paddingTop: 24,
        paddingBottom: 22,
        borderRight: "1px solid var(--color-divider)",
      }}
    >
      <div className="kick">{label}</div>
      <div
        className="num"
        style={{
          font: "800 44px/1 var(--font-heading)",
          letterSpacing: "-0.035em",
          marginTop: 14,
        }}
      >
        {value}
      </div>
      <div
        style={{
          font: "400 12px var(--font-body)",
          color: "var(--color-neutral-600)",
          marginTop: 12,
        }}
      >
        {meta}
      </div>
    </div>
  );
}

/** The phone version of HeroCell. */
export function MobileStat({
  label,
  value,
  meta,
}: {
  label: string;
  value: ReactNode;
  meta?: ReactNode;
}) {
  return (
    <div
      className="page-x"
      style={{
        paddingTop: 12,
        paddingBottom: 12,
        borderRight: "1px solid var(--color-divider)",
      }}
    >
      <div className="kick">{label}</div>
      <div
        className="num"
        style={{
          font: "700 22px/1 var(--font-heading)",
          letterSpacing: "-0.02em",
          marginTop: 8,
        }}
      >
        {value}
      </div>
      {meta ? (
        <div
          style={{
            font: "400 11px var(--font-body)",
            color: "var(--color-neutral-600)",
            marginTop: 6,
          }}
        >
          {meta}
        </div>
      ) : null}
    </div>
  );
}
