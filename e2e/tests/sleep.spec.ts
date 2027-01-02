import { test, expect } from "@playwright/test";

// Invented values: a night whose source knows the hours per stage but not when
// each stage was, which is what a session without staged segments looks like.
const night = {
  sessions: [
    {
      ID: 1,
      UserID: 1,
      Date: "2026-03-02T00:00:00Z",
      TotalSleep: 7,
      Asleep: 7,
      Core: 3.5,
      Deep: 1.5,
      REM: 2,
      InBed: 7.5,
      SleepStart: "2026-03-01T23:00:00Z",
      SleepEnd: "2026-03-02T06:30:00Z",
      InBedStart: "2026-03-01T23:00:00Z",
      InBedEnd: "2026-03-02T06:30:00Z",
    },
  ],
  stages: [
    ["Asleep", "2026-03-01T23:00:00Z", "2026-03-02T02:00:00Z", 3],
    ["Awake", "2026-03-02T02:00:00Z", "2026-03-02T02:30:00Z", 0.5],
    ["Asleep", "2026-03-02T02:30:00Z", "2026-03-02T06:30:00Z", 4],
  ].map(([Stage, StartTime, EndTime, DurationHr]) => ({ Stage, StartTime, EndTime, DurationHr, Source: "Example" })),
};

// Catches such a night being shown with 0 h of Deep and REM, and a hypnogram
// drawn from its awakenings alone.
for (const width of [390, 1280]) {
  test(`a night with stage totals only shows them, at width ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.route("**/api/v1/sleep?*", (route) => route.fulfill({ json: night }));
    await page.goto("/sleep?date=2026-03-02");
    const main = page.getByRole("main");
    await expect(main.getByText("The source recorded no stage sequence for this night.")).toBeVisible();
    await expect(main.getByTitle(/^Deep 1\D*30/)).toBeVisible();
    await expect(main.getByTitle(/^REM 2\D*00/)).toBeVisible();
    await expect(main.getByTitle(/^Awake 0\D*30/)).toBeVisible();
  });
}

// Catches a WHOOP setup that cannot be completed: the redirect URL to register
// missing, or the saved credentials not leading to the authorization step.
test("Settings takes WHOOP credentials and offers the authorization", async ({ page }) => {
  await page.goto("/settings?tab=whoop");
  await expect(page.getByLabel("Redirect URI")).toHaveValue(/\/whoop\/callback$/);
  await page.getByLabel("Client ID").fill("example-id");
  await page.getByLabel("Client secret").fill("example-secret");
  await page.getByRole("button", { name: "Save credentials" }).click();
  await expect(page.getByRole("button", { name: "Authorize with WHOOP" })).toBeVisible();
  page.once("dialog", (d) => d.accept());
  await page.getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByRole("button", { name: "Save credentials" })).toBeVisible();
});
