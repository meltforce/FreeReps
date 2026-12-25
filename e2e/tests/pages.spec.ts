import { test, expect } from "@playwright/test";

// Every page renders on the demo data without a script error and without a
// failed API request. The unit tests cover single functions and the HTTP
// checks of scripts/e2e cover the API; neither notices a page that throws
// while it draws the answer.

const pages = [
  { path: "/sleep", title: "Sleep" },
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

test("/correlations plots two metrics that share days", async ({ page }) => {
  await page.goto("/correlations?x=resting_heart_rate&y=heart_rate_variability");
  await expect(page.getByRole("heading", { name: "Correlations", exact: true, level: 1 })).toBeVisible();
  await expect(page.getByText(/^90 days · [1-9]\d* paired days$/)).toBeVisible();
  await expect(page.getByText("Not enough paired days to plot.")).toHaveCount(0);
  await page.waitForLoadState("networkidle");
});

test("a workout opens from the list", async ({ page, request }) => {
  const list = await (await request.get("/api/v1/workouts")).json();
  await page.goto(`/workouts/${list[0].ID}`);
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await page.waitForLoadState("networkidle");
});
