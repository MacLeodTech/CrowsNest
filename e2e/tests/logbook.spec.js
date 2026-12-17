const { test, expect } = require("@playwright/test");
const { signIn } = require("./helpers");

const STEAM_ID = "76561198036869882";

test.beforeEach(async ({ page }) => {
  await signIn(page);
});

test("the logbook shows the newest few rows and the rest on request", async ({ page }) => {
  const rows = page.locator("#activity-list li:not(.more)");
  await expect(rows).toHaveCount(8);
  const more = page.locator("#activity-list li.more button");
  await expect(more).toHaveText(/Show \d+ more/);
  await more.click();
  expect(await rows.count()).toBeGreaterThan(8);
  await expect(more).toHaveText("Show fewer");
  await more.click();
  await expect(rows).toHaveCount(8);
});

test("an admin can hide a player from time aboard and show them again", async ({ page }) => {
  const row = page.locator("#playtime-table tr", { hasText: STEAM_ID });
  await expect(row).toHaveCount(1);
  await row.getByRole("button", { name: /^Hide/ }).click();
  await page.locator("#confirm-ok").click();

  await expect(page.locator("#playtime-table tr", { hasText: STEAM_ID })).toHaveCount(0);
  await expect(page.locator("#playtime-table tr", { hasText: "ann" })).toHaveCount(2); // alpha and bravo
  await expect(page.locator("#hidden-players-summary")).toHaveText("Hidden players (1)");

  await page.reload(); // it stays hidden
  await expect(page.locator("#playtime-table tr", { hasText: STEAM_ID })).toHaveCount(0);

  await page.locator("#hidden-players-summary").click();
  await page.getByRole("button", { name: `Show ${STEAM_ID} again` }).click();
  await expect(page.locator("#playtime-table tr", { hasText: STEAM_ID })).toHaveCount(1);
  await expect(page.locator("#hidden-players")).toBeHidden();
});
