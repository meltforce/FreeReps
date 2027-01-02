import { test, expect } from "@playwright/test";

const tab = "/settings?tab=garmin";

// Catches a settings form that sends the wrong body or stays on the form after
// the key was accepted. Garmin itself is not reachable from the tests, so the
// answers are stubbed; the Go tests cover the handlers behind them.
test("a Garmin key is saved with its expiry date and the tab shows the import", async ({ page }) => {
  let saved: unknown = null;
  await page.route("**/api/v1/garmin/credentials", async (route) => {
    saved = route.request().postDataJSON();
    await route.fulfill({ json: { status: "saved" } });
  });
  await page.route("**/api/v1/garmin/status", (route) =>
    route.fulfill({
      json: saved
        ? { configured: true, key_expires_on: "2027-06-30", running: true, counts: { imported: 12, merged: 3 } }
        : { configured: false },
    }),
  );

  await page.goto(tab);
  const save = page.getByRole("button", { name: "Save API key" });
  await expect(save).toBeDisabled();
  await page.getByLabel("API key", { exact: true }).fill("synthetic-key");
  await expect(save).toBeDisabled();
  await page.getByLabel("Key expires on").fill("2027-06-30");
  await save.click();

  await expect(page.getByText("12 runs imported · 3 added to existing workouts")).toBeVisible();
  await expect(page.getByRole("button", { name: "Syncing…" })).toBeDisabled();
  expect(saved).toEqual({ api_key: "synthetic-key", key_expires_on: "2027-06-30" });
});

// Catches a status endpoint that is missing or fails without a key, which would
// leave the tab on "Loading…" for everyone who has not connected Garmin.
test("the Garmin tab offers the form while no key is stored", async ({ page }) => {
  await page.goto(tab);
  await expect(page.getByLabel("Key expires on")).toBeVisible();
  await expect(page.getByText("Connected")).toHaveCount(0);
});
