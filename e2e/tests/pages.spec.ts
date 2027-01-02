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

// Catches the detail endpoint no longer returning the readings beside the
// minutes, which puts the chart back to one point per minute.
test("a workout carries its individual heart rate readings", async ({ request }) => {
  const list = await (await request.get("/api/v1/workouts?start=2000-01-01")).json();
  const run = list.find((w: { Name: string }) => w.Name === "Running");
  const detail = await (await request.get(`/api/v1/workouts/${run.ID}`)).json();
  // The demo run is recorded every 5 seconds.
  expect(detail.HeartRateSamples.length).toBeGreaterThan(detail.DurationSec / 6);
});

// Catches the running figures missing from a run, shown for another type, or
// pace missing from a type other than running.
test("a run shows its form and a walk its pace", async ({ page, request }) => {
  const list: { ID: string; Name: string }[] = await (await request.get("/api/v1/workouts?start=2000-01-01")).json();
  const figure = (label: string) => page.getByRole("main").getByText(label, { exact: true }).locator("..");
  await page.goto(`/workouts/${list.find(w => w.Name === "Running")!.ID}`);
  await expect(figure("Avg power")).toHaveText(/2\d\d\s*W/);
  await expect(figure("Stride length")).toHaveText(/1\.0\d\s*m/);
  await expect(figure("Ground contact")).toHaveText(/2\d\d\s*ms/);
  await expect(figure("Vertical osc.")).toHaveText(/[89]\.\d\s*cm/);
  await page.goto(`/workouts/${list.find(w => w.Name === "Walking")!.ID}`);
  await expect(figure("Avg pace")).toHaveText(/\d+:\d\d\s*min\/km/);
  await expect(figure("Avg power")).toHaveCount(0);
});

// Catches the chart drawing the minutes although readings are there, or
// drawing nothing for a workout that has only minutes. The values are invented.
for (const withSamples of [true, false]) {
  test(`the heart rate chart draws ${withSamples ? "the readings" : "the minutes without readings"}`, async ({ page }) => {
    const at = (s: number) => new Date(Date.UTC(2026, 0, 1, 10, 0, s)).toISOString();
    await page.route("**/api/v1/workouts/example", route => route.fulfill({ json: {
      ID: "example", Name: "Running", StartTime: at(0), DurationSec: 600,
      HeartRateData: Array.from({ length: 10 }, (_, i) => ({ Time: at(i * 60), MinBPM: 100, AvgBPM: 120, MaxBPM: 160 })),
      HeartRateSamples: withSamples ? Array.from({ length: 120 }, (_, i) => ({ Time: at(i * 5), BPM: 155 })) : undefined,
    } }));
    await page.goto("/workouts/example");
    await page.locator(".u-over").hover();
    await expect(page.locator(".u-legend .u-series").last().locator(".u-value")).toHaveText(withSamples ? "155" : "120");
  });
}

// Catches zooming that enlarges the averages without loading detail, a surge
// the axis cuts off, or a double click that leaves the detail of the zoomed
// range behind. An invented steady hour holds one surge of 20 seconds, which a
// minute averages away.
test("zooming into the heart rate chart shows more detail", async ({ page }) => {
  const at = (s: number) => new Date(Date.UTC(2026, 0, 1, 10, 0, s)).toISOString();
  await page.route("**/api/v1/workouts/example", route => route.fulfill({ json: {
    ID: "example", Name: "Running", StartTime: at(0), DurationSec: 3600,
    HeartRateData: Array.from({ length: 60 }, (_, i) => ({ Time: at(i * 60), MinBPM: 140, AvgBPM: 140, MaxBPM: 180 })),
    HeartRateSamples: Array.from({ length: 720 }, (_, i) => ({ Time: at(i * 5), BPM: i >= 360 && i < 364 ? 180 : 140 })),
  } }));
  await page.goto("/workouts/example");
  const plot = page.locator(".u-over");
  const value = page.locator(".u-legend .u-series").last().locator(".u-value");
  // The chart is rebuilt when the zone edges arrive after the workout.
  await page.waitForLoadState("networkidle");
  await plot.scrollIntoViewIfNeeded();
  const box = (await plot.boundingBox())!;
  const y = box.y + box.height / 2;
  // The highest value the legend shows while the pointer crosses the chart.
  const peak = async () => {
    let highest = 0;
    for (let i = 1; i < 100; i++) {
      await page.mouse.move(box.x + (box.width * i) / 100, y);
      highest = Math.max(highest, Number(await value.textContent()) || 0);
    }
    return highest;
  };
  expect(await peak()).toBeLessThan(160);
  await page.mouse.move(box.x + box.width * 0.45, y);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width * 0.55, y, { steps: 5 });
  await page.mouse.up();
  await expect.poll(peak).toBe(180);
  // The y range has to follow as well, or the surge is cut off at the top.
  let top = Infinity;
  for (let i = 40; i < 60; i++) {
    await page.mouse.move(box.x + (box.width * i) / 100, y);
    top = Math.min(top, (await page.locator(".u-cursor-pt").boundingBox())?.y ?? Infinity);
  }
  expect(top).toBeGreaterThan(box.y);
  await plot.dblclick();
  await expect.poll(peak).toBeLessThan(160);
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
