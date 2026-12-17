const { test, expect } = require("@playwright/test");
const { signIn } = require("./helpers");

test("Games page: fleet first, the picker behind Add a game, Cancel returns to the fleet", async ({ page }) => {
  await signIn(page);
  await page.goto("/games");
  await expect(page.locator("#panel-fleet")).toBeVisible();
  await expect(page.locator("#panel-add")).toBeHidden();
  await page.click("#tab-add");
  await expect(page.locator("#panel-add")).toBeVisible();
  await expect(page.locator("#panel-fleet")).toBeHidden();
  await expect(page.locator("#tab-add")).toHaveAttribute("aria-selected", "true");
  await page.click("#module-demo");
  await expect(page.locator("#setup")).toBeVisible();
  await page.click("#tab-fleet");
  await expect(page.locator("#panel-fleet")).toBeVisible();
});

test("Games page: a deep link to a module opens the picker", async ({ page }) => {
  await signIn(page);
  await page.goto("/games#module-demo");
  await expect(page.locator("#panel-add")).toBeVisible();
  await expect(page.locator("#setup")).toBeVisible();
});

test("Games page: the fleet card keeps rare actions in a menu", async ({ page }) => {
  await signIn(page);
  await page.goto("/games");
  await page.click("#tab-add");
  await page.click("#defaults-demo");
  await expect(page.locator("#progress-title")).toContainText("is ready", { timeout: 20_000 });
  await page.goto("/games");
  const card = page.locator(".fleet-card").first();
  await expect(card.getByRole("button", { name: "Settings" })).toBeVisible();
  await expect(card.getByRole("button", { name: "Disable", exact: true })).toBeHidden();
  await card.locator(".card-menu > summary").click();
  await expect(card.getByRole("button", { name: "Disable", exact: true })).toBeVisible();
  await expect(card.getByRole("button", { name: "Make a copy" })).toBeVisible();
});

test("Settings: policy and modules share the Game safety pane, and the old links still work", async ({ page }) => {
  await signIn(page);
  for (const hash of ["safety", "policy", "modules"]) {
    await page.goto(`/settings#${hash}`);
    await expect(page.locator('.settings-pane[data-pane="safety"]')).toBeVisible();
    await expect(page.locator('.settings-nav a[data-pane="safety"]')).toHaveAttribute("aria-current", "page");
  }
});

test("Settings: the search box narrows the sidebar", async ({ page }) => {
  await signIn(page);
  await page.goto("/settings#general");
  await page.fill("#settings-search", "passkey");
  await expect(page.locator('.settings-nav a[data-pane="signin"]')).toBeVisible();
  await expect(page.locator('.settings-nav a[data-pane="backups"]')).toBeHidden();
  await page.fill("#settings-search", "zzzz");
  await expect(page.locator("#settings-search-none")).toBeVisible();
  await page.fill("#settings-search", "ports");
  await page.press("#settings-search", "Enter");
  await expect(page).toHaveURL(/#safety$/);
});
