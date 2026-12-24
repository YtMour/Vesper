// Frontend productization screenshots — real VPS data through the local
// preview proxy (vite preview → SSH tunnel → central :8080).
//
// Usage: node scripts/shoot-frontend.mjs <baseURL> <outDir>
//   VESPER_E2E_PASSWORD env or ../.ops/tmp/adminpw.txt fallback.

// pnpm strict node_modules: `playwright` is not a direct dep, resolve the
// .pnpm path that @playwright/test ships (stable for this lockfile).
import { createRequire } from "node:module";
import { pathToFileURL } from "node:url";
const require_ = createRequire(import.meta.url);
const testPkg = dirname(require_.resolve("@playwright/test/package.json"));
// .pnpm layout: <store>/node_modules/@playwright/test → siblings at
// <store>/node_modules/playwright (the package @playwright/test depends on).
const pwPath = join(testPkg, "..", "..", "playwright", "index.mjs");
const { chromium } = await import(pathToFileURL(pwPath).href);
import { mkdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = dirname(fileURLToPath(import.meta.url));
const BASE = process.argv[2] ?? "http://127.0.0.1:4180";
const OUT = process.argv[3] ?? join(root, "..", "docs", "screenshots", "frontend-v1");
const PASSWORD =
  process.env.VESPER_E2E_PASSWORD ??
  readFileSync(join(root, "..", "..", ".ops", "tmp", "adminpw.txt"), "utf-8").trim();

mkdirSync(OUT, { recursive: true });

const browser = await chromium.launch();
const errors = [];

async function shoot(page, name, waitMs = 1200) {
  await page.waitForTimeout(waitMs);
  await page.screenshot({ path: join(OUT, name), fullPage: false });
  console.log(`shot ${name}`);
}

// ---- desktop 1440x900 -------------------------------------------------------
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await ctx.newPage();
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));

// 1. Login (pre-auth)
await page.goto(`${BASE}/login`, { waitUntil: "domcontentloaded" });
await shoot(page, "01-login.png", 800);

// login
await page.locator("form input[type=password]").fill(PASSWORD);
await page.locator("button[type=submit]").click();
await page.waitForURL(/\/$|\/servers/, { timeout: 15000 }).catch(() => undefined);
await page.waitForTimeout(1500);

// 2. Overview
await shoot(page, "02-overview.png", 1500);

// server id via the API (same context cookies)
const api = await ctx.request.get(`${BASE}/api/v1/servers`);
const servers = (await api.json()).items ?? [];
const sid = (servers.find((s) => s.status === "online") ?? servers[0])?.id;
const tasksApi = await ctx.request.get(`${BASE}/api/v1/tasks?limit=1`);
const latestTask = (await tasksApi.json()).items?.[0]?.id;

// 3. Servers
await page.goto(`${BASE}/servers`, { waitUntil: "domcontentloaded" });
await shoot(page, "03-servers.png");

// 4. Server detail (overview tab)
if (sid) {
  await page.goto(`${BASE}/servers/${sid}`, { waitUntil: "domcontentloaded" });
  await shoot(page, "04-server-detail.png", 3000);

  // 5. Container detail (m21-secret exists on the acceptance VPS)
  await page.goto(`${BASE}/servers/${sid}/containers/m21-secret`, { waitUntil: "domcontentloaded" });
  await shoot(page, "05-container-detail.png", 4000);
}

// 6. Docker
await page.goto(`${BASE}/docker`, { waitUntil: "domcontentloaded" });
await shoot(page, "06-docker.png", 4000);

// 7. Tasks + detail
await page.goto(`${BASE}/tasks`, { waitUntil: "domcontentloaded" });
await shoot(page, "07-tasks.png");
if (latestTask) {
  await page.goto(`${BASE}/tasks/${latestTask}`, { waitUntil: "domcontentloaded" });
  await shoot(page, "08-task-detail.png", 1200);
}

// 9. Audit
await page.goto(`${BASE}/audit`, { waitUntil: "domcontentloaded" });
await shoot(page, "09-audit.png", 1200);

// 10. Settings
await page.goto(`${BASE}/settings`, { waitUntil: "domcontentloaded" });
await shoot(page, "10-settings.png");
await ctx.close();

// ---- tablet 768x1024 ----------------------------------------------------------
const tab = await browser.newContext({ viewport: { width: 768, height: 1024 } });
const tpage = await tab.newPage();
await tpage.goto(`${BASE}/login`, { waitUntil: "domcontentloaded" });
await tpage.locator("form input[type=password]").fill(PASSWORD);
await tpage.locator("button[type=submit]").click();
await tpage.waitForTimeout(2000);
await tpage.screenshot({ path: join(OUT, "11-overview-tablet-768.png") });
console.log("shot 11-overview-tablet-768.png");
await tpage.goto(`${BASE}/servers`, { waitUntil: "domcontentloaded" });
await tpage.waitForTimeout(1200);
await tpage.screenshot({ path: join(OUT, "12-servers-tablet-768.png") });
console.log("shot 12-servers-tablet-768.png");
await tab.close();

// ---- mobile 375x812 --------------------------------------------------------------
const mob = await browser.newContext({ viewport: { width: 375, height: 812 } });
const mpage = await mob.newPage();
await mpage.goto(`${BASE}/login`, { waitUntil: "domcontentloaded" });
await mpage.locator("form input[type=password]").fill(PASSWORD);
await mpage.locator("button[type=submit]").click();
await mpage.waitForTimeout(2000);
await mpage.screenshot({ path: join(OUT, "13-overview-mobile-375.png") });
console.log("shot 13-overview-mobile-375.png");
// open the mobile nav drawer
await mpage.locator('button[aria-label="打开导航"]').click().catch(() => undefined);
await mpage.waitForTimeout(600);
await mpage.screenshot({ path: join(OUT, "14-mobile-nav-375.png") });
console.log("shot 14-mobile-nav-375.png");
await mob.close();

await browser.close();
console.log(errors.length ? `page errors:\n${errors.join("\n")}` : "no page errors");
console.log(`done -> ${OUT}`);