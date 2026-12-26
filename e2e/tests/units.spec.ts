import { test, expect } from "@playwright/test";

// Keep a preview's preferences untouched. Stable sample values catch labels
// changing without the number, and an offset being applied to the deviation.
test("unit choices survive navigation and convert workouts, statistics and CSV", async ({ page }) => {
  let prefs = {
    distance: "km", weight: "kg", swimming: "m", energy: "kcal",
    elevation: "m", speed: "m/s", temperature: "°C",
  };
  await page.route("**/api/v1/preferences/units", async (route) => {
    if (route.request().method() === "PUT") {
      prefs = route.request().postDataJSON();
      await route.fulfill({ json: { status: "saved" } });
    } else {
      await route.fulfill({ json: prefs });
    }
  });
  await page.goto("/settings?tab=identity");
  for (const [label, value] of [
    ["Distance", "mi"], ["Elevation", "ft"], ["Speed", "mph"], ["Temperature", "°F"],
  ]) {
    const group = page.getByRole("radiogroup", { name: label + " unit" });
    const input = group.locator('input[value="' + value + '"]');
    await expect(input).toBeEnabled();
    await group.getByText(value, { exact: true }).click();
    await expect(input).toBeChecked();
  }

  await page.route("**/api/v1/workouts/example", route => route.fulfill({ json: {
    ID: "example", Name: "Running", StartTime: "2026-01-01T10:00:00Z",
    Distance: 1609.344, DistanceUnits: "m", DurationSec: 600, ElevationUp: 30.48,
  } }));
  await page.goto("/workouts/example");
  await expect(page.getByText("Avg pace", { exact: true }).locator("..")).toHaveText(/10:00\s*min\/mi/);
  await expect(page.getByText("Elevation", { exact: true }).locator("..")).toHaveText(/100\s*ft/);

  await page.route("**/api/v1/metrics/available", route => route.fulfill({
    json: [
      { metric_name: "body_temperature", display_unit: "°C", category: "body", display_multiplier: 1 },
      { metric_name: "running_speed", display_unit: "m/s", category: "fitness", display_multiplier: 1 },
    ],
  }));
  await page.route("**/api/v1/timeseries?*", route => route.fulfill({
    json: [{ time: "2026-01-01T10:00:00Z", avg: route.request().url().includes("running_speed") ? 2.68224 : 37 }],
  }));
  await page.route("**/api/v1/metrics/stats?*", route => route.fulfill({
    json: { avg: 37, min: 36, max: 38, stddev: 1, count: 3 },
  }));
  const stat = (label: string) => page.getByText(label, { exact: true }).locator("..");
  await page.goto("/metrics?metric=running_speed");
  await expect(page.getByText(/^mph ·/)).toBeVisible();
  await expect(stat("Latest")).toHaveText(/Latest\s*6$/);
  await page.goto("/metrics?metric=body_temperature");
  await expect(stat("Latest")).toHaveText(/98\.6/);
  await expect(stat("Std dev")).toHaveText(/Std dev\s*1\.8$/);
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export CSV" }).click();
  const csv = await (await download).createReadStream();
  let text = "";
  csv.setEncoding("utf8");
  for await (const chunk of csv) text += chunk;
  expect(text).toContain("value (°F)");
  expect(text).toContain(",98.6");
});
