// frontend/route-tour.mjs — M2.10 full-page sweep: log in, visit every route,
// collect console errors + page errors, screenshot each page to tools/tour/.
// Usage: cd frontend && node route-tour.mjs [tag]
import { chromium } from "@playwright/test";
import { mkdirSync } from "node:fs";

const BASE = process.env.VESPER_HOST ? `http://${process.env.VESPER_HOST}:30081` : "http://127.0.0.1:30081";
const TAG = process.argv[2] ?? "tour";
const OUT = `D:/Github/Vesper/tools/tour/${TAG}`;
mkdirSync(OUT, { recursive: true });

const ROUTES = [
  ["/", "overview"],
  ["/docker", "docker"],
  ["/compose", "compose"],
  ["/firewall", "firewall"],
  ["/cronjobs", "cronjobs"],
  ["/files", "files"],
  ["/process", "process"],
  ["/snapshots", "snapshots"],
  ["/system", "system"],
  ["/databases", "databases"],
  ["/security", "security"],
  ["/sites", "sites"],
  ["/tasks", "tasks"],
  ["/audit", "audit"],
  ["/settings", "settings"],
];

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const errors = [];
page.on("console", (m) => {
  if (m.type() === "error") errors.push(`[console] ${page.url()}: ${m.text().slice(0, 160)}`);
});
page.on("pageerror", (e) => errors.push(`[pageerror] ${page.url()}: ${String(e).slice(0, 160)}`));

await page.goto(`${BASE}/login`);
await page.fill("form input:not([type=password])", "admin");
await page.fill("input[type=password]", "YMadmin159");
await page.click("button[type=submit]");
await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});

for (const [route, name] of ROUTES) {
  errors.length = 0;
  await page.goto(`${BASE}${route}`, { waitUntil: "domcontentloaded" });
  await page.waitForTimeout(2600); // let queries settle (SSE + refetches)
  await page.screenshot({ path: `${OUT}/${name}.png` });
  const bad = errors.filter((e) => !e.includes("favicon"));
  console.log(`${bad.length ? "ERR" : "ok "} ${route}${bad.length ? ` (${bad.length})` : ""}`);
  for (const e of bad.slice(0, 3)) console.log("     ", e);
}

// mobile pass at 390px on the table-heavy pages
const mob = await browser.newPage({ viewport: { width: 390, height: 844 } });
mob.on("pageerror", (e) => errors.push(`[mobile pageerror] ${mob.url()}: ${String(e).slice(0, 120)}`));
for (const [route, name] of [["/files", "files"], ["/sites", "sites"], ["/databases", "databases"], ["/process", "process"], ["/cronjobs", "cronjobs"], ["/snapshots", "snapshots"]]) {
  await mob.goto(`${BASE}${route}`, { waitUntil: "domcontentloaded" });
  await mob.waitForTimeout(2200);
  await mob.screenshot({ path: `${OUT}/m-${name}.png` });
  // horizontal overflow check: document scrollWidth vs viewport
  const overflow = await mob.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  console.log(`${overflow > 2 ? "OVERFLOW" : "ok "} mobile ${route} (+${overflow}px)`);
}

console.log("tour done →", OUT);
await browser.close();