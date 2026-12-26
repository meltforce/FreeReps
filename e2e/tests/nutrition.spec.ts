import { test, expect, type Page } from "@playwright/test";

const DAY = 86400000;
const iso = (t: number) => new Date(t).toISOString().slice(0, 10);

const entry = (date: string, energy: number | null, protein: number | null, carbs: number | null, fat: number | null) => ({
  date, energy_kcal: energy, protein_g: protein, carbohydrates_g: carbs, fat_g: fat,
});

// Fixed values: today without an entry, a full day, a day without any entry
// and a day with calories and a recorded zero.
async function mockDays(page: Page) {
  const now = Date.now();
  const days = [
    entry(iso(now - 3 * DAY), 1000, null, null, 0),
    entry(iso(now - 2 * DAY), null, null, null, null),
    entry(iso(now - DAY), 2000, 100, 250, 60),
    entry(iso(now), null, null, null, null),
  ];
  await page.route("**/api/v1/nutrition?*", (route) => {
    const end = new URL(route.request().url()).searchParams.get("end")!;
    return route.fulfill({ json: { days: days.filter((d) => d.date <= end) } });
  });
  return days;
}

// Catches an unrecorded day or nutrient being shown as 0 or counted in the
// average, and a recorded 0 being shown as missing.
for (const width of [390, 1280]) {
  test(`missing intake is not recorded, not zero, at width ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const days = await mockDays(page);
    await page.goto("/nutrition");
    const figures = page.getByTestId("day-figures");
    await expect(figures.getByText("Not recorded", { exact: true })).toHaveCount(4);
    if (width === 1280) {
      await expect(figures).toContainText("1 500 kcal on average over 2 recorded days");
    } else {
      await expect(figures).toContainText("Average 1 500 kcal · 2 days");
    }

    const row = (i: number) => page.locator(`tr[data-day="${days[i].date}"]`);
    await expect(row(1).locator("td")).toHaveCount(2);
    await expect(row(1)).toContainText("Not recorded");
    await expect(row(0).locator("td").nth(1)).toHaveText("1 000");
    await expect(row(0).locator("td").nth(4)).toHaveText("0");
    if (width === 1280) await expect(row(0).locator("td").nth(2)).toHaveText("Not recorded");
    else await expect(row(0).getByLabel("Not recorded")).toHaveCount(2);

    await page.getByRole("button", { name: "Previous day" }).click();
    await expect(figures).toContainText("2 000");
    await expect(figures.getByText("Not recorded", { exact: true })).toHaveCount(0);

    // The table with its five columns must not widen the page on a phone.
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(overflow).toBeLessThanOrEqual(0);
  });
}

test.describe("in another time zone", () => {
  test.use({ timezoneId: "Pacific/Kiritimati" });

  // Catches the page asking for UTC days: 13:00Z is already the next day there.
  test("the window ends on the local day and names the zone", async ({ page }) => {
    await page.clock.setFixedTime(new Date("2026-03-01T13:00:00Z"));
    const request = page.waitForRequest("**/api/v1/nutrition?*");
    await page.goto("/nutrition?range=7d");
    const q = new URL((await request).url()).searchParams;
    expect(Object.fromEntries(q)).toEqual({ start: "2026-02-24", end: "2026-03-02", tz: "Pacific/Kiritimati" });
  });
});

// Catches the choice being lost on a reload, and the page staying in the
// navigation of someone who hid it.
test("Settings hides the page from the navigation", async ({ page }) => {
  const link = page.getByRole("navigation").getByRole("link", { name: "Nutrition" });
  const labels = page.getByRole("navigation").getByRole("link");
  await page.goto("/settings?tab=identity");
  await expect(link).toBeVisible();
  expect((await labels.allTextContents()).slice(3, 6)).toEqual(["Workouts", "Nutrition", "Metrics"]);

  const choice = page.getByRole("radiogroup", { name: "Nutrition page" });
  try {
    await choice.getByText("Hide", { exact: true }).click();
    await expect(link).toHaveCount(0);
    await page.reload();
    await expect(choice.getByRole("radio", { name: "Hide" })).toBeChecked();
    await expect(link).toHaveCount(0);
    await choice.getByText("Show", { exact: true }).click();
    await expect(link).toBeVisible();
  } finally {
    await page.request.put("/api/v1/preferences/nutrition-page", { data: { visible: true } });
  }
});

// Catches an empty page being listed for someone who logs caffeine only.
test("the page is not listed without calories or macronutrients", async ({ page }) => {
  await page.route("**/api/v1/metrics/available", (route) => route.fulfill({ json: [
    { metric_name: "dietary_caffeine", category: "nutrition", display_label: "Caffeine", display_unit: "mg", is_cumulative: true, display_multiplier: 1, visible: false },
  ] }));
  await page.goto("/settings?tab=identity");
  await expect(page.getByText("It appears with the first entry.")).toBeVisible();
  await expect(page.getByRole("navigation").getByRole("link", { name: "Nutrition" })).toHaveCount(0);
});

// Catches the phone, whose tab bar has no room for the page, losing the way in.
test("the phone reaches the page from Today", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 900 });
  await page.goto("/");
  await page.getByRole("link", { name: "Nutrition →" }).click();
  await expect(page.getByRole("heading", { name: "Nutrition", level: 1 })).toBeVisible();
});

// Catches intake metrics missing from an axis, or an axis that takes them and
// finds no days to pair.
test("intake can be put on both correlation axes", async ({ page }) => {
  await page.goto("/correlations");
  for (const axis of ["X axis", "Y axis"]) {
    const options = page.getByLabel(axis).locator('optgroup[label="Nutrition"] option');
    await expect(options).toHaveCount(4);
  }
  await page.getByLabel("X axis").selectOption("dietary_energy_consumed");
  await page.getByLabel("Y axis").selectOption("dietary_protein");
  await expect(page.getByText(/^90 days · [1-9]\d* paired days$/)).toBeVisible();
  await expect(page.getByText("Not enough paired days to plot.")).toHaveCount(0);
});

// Catches calories being unavailable as one of the four numbers on Today. The
// save is answered here, so that a preview keeps its choice.
test("calories can be a hero number", async ({ page }) => {
  let saved: string[] = [];
  await page.route("**/api/v1/preferences/front-page-heroes", (route) => {
    saved = route.request().postDataJSON();
    return route.fulfill({ json: { status: "saved" } });
  });
  await page.route("**/api/v1/metrics/visibility", (route) => route.fulfill({ json: { status: "saved" } }));
  await page.goto("/settings?tab=front-page");
  await page.getByRole("button", { name: /×$/ }).first().click();
  await page.getByText("Energy Consumed", { exact: true }).locator("..").getByRole("button").click();
  await page.getByRole("button", { name: /^Save/ }).click();
  await expect.poll(() => saved).toContain("dietary_energy_consumed");
});

// Catches the browser drawing its part of a date field, the calendar icon, in
// black on the dark ground.
for (const [name, scheme, stored, want] of [
  ["dark by choice", "light", "dark", "dark"],
  ["dark by system", "dark", "auto", "dark"],
  ["light by choice", "dark", "light", "normal"],
] as const) {
  test(`date fields follow the theme: ${name}`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme });
    await page.addInitScript((theme) => localStorage.setItem("freereps.theme", theme), stored);
    await page.goto("/nutrition");
    await expect(page.getByLabel("Day", { exact: true })).toHaveCSS("color-scheme", want);
  });
}
