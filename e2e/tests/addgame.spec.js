const { test, expect } = require("@playwright/test");
const { signIn } = require("./helpers");

test("add a game from the Games page", async ({ page }) => {
  await signIn(page);
  await page.goto("/games");
  await page.click("#tab-add");
  await page.click("#module-demo");
  await page.fill('input[name="display_name"]', "Family Demo");
  await page.fill('input[name="id"]', "family-demo");
  await expect(page.locator("#enable")).toBeEnabled();
  await page.click("#enable");
  await expect(page.locator("#progress-title")).toContainText("is ready", { timeout: 20_000 });
  await expect(page.locator("#progress-done")).toBeVisible();
});

test("add a game with defaults: one click, nothing typed", async ({ page }) => {
  await signIn(page);
  await page.goto("/games");
  await page.click("#tab-add");
  await page.click("#defaults-demo");
  await expect(page.locator("#progress-title")).toContainText("is ready", { timeout: 20_000 });
  await expect(page.locator("#progress-generated")).toContainText("join_password: made-up-pw");
});

test("a game that needs a policy exception asks for consent, then shows the host command", async ({ page }) => {
  await signIn(page);
  await page.goto("/games");
  await page.click("#tab-add");
  await page.click("#module-demo");
  await page.fill('input[name="id"]', "lan-demo");
  await expect(page.locator("#enable")).toBeDisabled();
  await page.getByRole("button", { name: /Review what this allows/ }).click();
  const dlg = page.locator("#exception-dialog");
  await expect(dlg).toBeVisible();
  await expect(dlg).toContainText("fixed address 10.0.0.9");
  await expect(page.locator("#exception-command")).toBeHidden();
  await page.check("#exception-accept");
  await expect(page.locator("#exception-command")).toContainText("policy allow-exception");
  await page.click("#exception-cancel");
  await expect(dlg).toBeHidden();
});

test("a game whose container was deleted offers to download and recreate it", async ({ page }) => {
  await signIn(page);
  await page.goto("/games");
  await page.click("#tab-add");
  await page.click("#module-demo");
  await page.fill('input[name="display_name"]', "Lost Demo");
  await page.fill('input[name="id"]', "lost-demo");
  await expect(page.locator("#enable")).toBeEnabled();
  await page.click("#enable");
  await expect(page.locator("#progress-title")).toContainText("is ready", { timeout: 20_000 });
  await page.goto("/games");
  const fix = page.getByRole("button", { name: "Download and recreate" });
  await expect(fix).toBeVisible();
  await expect(page.getByText("container is missing from the host")).toBeVisible();
  await fix.click();
  await expect(fix).toBeHidden({ timeout: 10_000 });
});
