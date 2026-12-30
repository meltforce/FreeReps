import { test, expect } from "@playwright/test";

// Every page renders on the demo data without a script error and without a
// failed API request. The unit tests cover single functions and the HTTP
// checks of scripts/e2e cover the API; neither notices a page that throws
// while it draws the answer.

const pages = [
  { path: "/sleep", title: "Sleep" },
  { path: "/nutrition", title: "Nutrition" },
  { path: "/workouts", title: "Workouts" },
  { path: "/metrics", title: "Metrics" },
  { path: "/trends", title: "Trends" },
  { path: "/settings", title: "Settings" },
];

test.beforeEach(async ({ page }) => {
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push(`script error: ${e.message}`));
  page.on("response", (r) => {
    if (r.url().includes("/api/") && r.status() >= 400) problems.push(`${r.status()} ${r.url()}`);
  });
  (page as unknown as { problems: string[] }).problems = problems;
});

test.afterEach(async ({ page }) => {
  expect((page as unknown as { problems: string[] }).problems).toEqual([]);
});

for (const p of pages) {
  test(`${p.path} renders`, async ({ page }) => {
    await page.goto(p.path);
    await expect(page.getByRole("heading", { name: p.title, exact: true, level: 1 })).toBeVisible();
    await page.waitForLoadState("networkidle");
  });
}

test("the front page shows values of the demo data", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("main")).toContainText(/\d/);
  await page.waitForLoadState("networkidle");
});

test("/correlations plots its default metrics", async ({ page }) => {
  await page.goto("/correlations");
  await expect(page.getByRole("heading", { name: "Correlations", exact: true, level: 1 })).toBeVisible();
  await expect(page.getByText(/^90 days · [1-9]\d* paired days$/)).toBeVisible();
  await expect(page.getByText("Not enough paired days to plot.")).toHaveCount(0);
  await page.waitForLoadState("networkidle");
});

// A saved link must load a real workout, even when a session from sets is first.
test("a recorded workout opens by URL", async ({ page, request }) => {
  const list = await (await request.get("/api/v1/workouts?start=2000-01-01")).json();
  const run = list.find((w: { Name: string }) => w.Name === "Running");
  await page.goto(`/workouts/${run.ID}`);
  await expect(page.getByRole("heading", { name: "Outdoor Run" })).toBeVisible();
  await page.waitForLoadState("networkidle");
});

// Neither list layout may depend on transient router state for synthetic IDs.
for (const width of [390, 1280]) {
  test(`a strength session opens and reloads at width ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const response = page.waitForResponse(r => new URL(r.url()).pathname === "/api/v1/workouts");
    await page.goto("/workouts");
    const list = await (await response).json();
    const session = list.find((w: { Source: string }) => w.Source === "demo");
    await page.locator(`[data-workout-id="${session.ID}"]`).click();
    await expect(page).toHaveURL(new RegExp(`/workouts/${session.ID}$`));
    const title = page.getByRole("heading", { name: session.alpha_session_name, exact: true });
    const exercises = page.getByRole("heading", { name: "Exercises" });
    await expect(title).toBeVisible();
    await expect(exercises).toBeVisible();
    await page.reload();
    await expect(title).toBeVisible();
    await expect(exercises).toBeVisible();
  });
}

// Catches a figure wrapping alone into a second row: a run with heart rate,
// energy, distance, pace and elevation has seven of them.
for (const [width, rows] of [[390, [2, 2, 2, 1]], [1280, [4, 3]]] as const) {
  test(`the figures of a run fill every row at width ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.route("**/api/v1/workouts/example", route => route.fulfill({ json: {
      ID: "example", Name: "Running", StartTime: "2026-01-01T10:00:00Z", DurationSec: 3120,
      ActiveEnergyBurned: 612, ActiveEnergyUnits: "kcal", AvgHeartRate: 151, MaxHeartRate: 174,
      Distance: 10020, DistanceUnits: "m", ElevationUp: 84,
    } }));
    await page.goto("/workouts/example");
    const grid = page.getByText("Avg pace", { exact: true }).locator("../..");
    await expect(grid.locator("> div")).toHaveCount(7);
    const boxes = await grid.locator("> div").evaluateAll(tiles => tiles.map(t => {
      const { top, right } = t.getBoundingClientRect();
      return { top: Math.round(top), right: Math.round(right) };
    }));
    const tops = [...new Set(boxes.map(b => b.top))];
    const byRow = tops.map(top => boxes.filter(b => b.top === top));
    expect(byRow.map(r => r.length)).toEqual(rows);
    for (const row of byRow) expect(Math.max(...row.map(b => b.right))).toBe(width);
  });
}

// The alert channel belongs to the instance, and its routes answer 404 to a
// non-admin. A tab shown anyway would greet every other user with an error.
for (const admin of [true, false]) {
  test(`the Alerts tab with is_admin ${admin}`, async ({ page }) => {
    await page.route("**/api/v1/me", async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), is_admin: admin } });
    });
    const me = page.waitForResponse("**/api/v1/me");
    await page.goto("/settings");
    await me;
    await expect(page.getByRole("button", { name: "Ingest", exact: true })).toBeVisible();
    await page.waitForLoadState("networkidle");
    await expect(page.getByRole("button", { name: "Alerts", exact: true })).toHaveCount(admin ? 1 : 0);
  });
}
