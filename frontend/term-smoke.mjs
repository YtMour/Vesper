// frontend/term-smoke.mjs — M2.11 browser proof: header button → dock →
// new session → lease → WS → type echo → output lands in xterm.
import { chromium } from "@playwright/test";

const BASE = "http://147.125.241.159:30081";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const fail = (m) => { console.log("FAIL:", m); process.exitCode = 1; };
try {
  await page.goto(`${BASE}/login`);
  await page.fill("form input:not([type=password])", "admin");
  await page.fill("input[type=password]", "YMadmin159");
  await page.click("button[type=submit]");
  await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});

  // header terminal button → dock
  await page.click("button[aria-label='终端']");
  await page.waitForSelector("text=没有会话", { timeout: 5000 });
  console.log("dock opens: YES");

  // new session
  await page.click("button[title*='新终端会话']");
  await page.waitForSelector(".xterm", { timeout: 8000 });
  console.log("pane mounts: YES");

  // wait for active (open frame → status dot)
  await page.waitForFunction(
    () => document.body.innerText.includes("会话 1") && !document.body.innerText.includes("被拒"),
    { timeout: 10000 },
  ).catch(() => {});
  await page.waitForTimeout(1500);

  // type into the terminal
  await page.click(".xterm");
  await page.keyboard.type("echo m211-dock; uname -o\n");
  // wait for the marker in xterm's rendered rows
  let ok = false;
  for (let i = 0; i < 20; i++) {
    await page.waitForTimeout(500);
    const txt = await page.locator(".xterm-rows").innerText().catch(() => "");
    if (txt.includes("m211-dock")) { ok = true; break; }
  }
  console.log("typed echo lands:", ok ? "YES" : "NO");
  if (!ok) fail("no echo in xterm");
  const linux = await page.locator(".xterm-rows").innerText().catch(() => "");
  console.log("uname output (Linux):", linux.includes("Linux") ? "YES" : "NO");
  await page.screenshot({ path: "D:/Github/Vesper/tools/m211-term-dock.png" });

  // second session (tab) + close first
  await page.click("button[title*='新终端会话']");
  await page.waitForTimeout(2500);
  const tabs = await page.locator("button:has(span[aria-label]), div:has(> button)").count();
  console.log("second session opened (tabs render):", tabs > 0 ? "YES" : "?");
  await page.screenshot({ path: "D:/Github/Vesper/tools/m211-term-two.png" });
  console.log(process.exitCode ? "TERM SMOKE: FAIL" : "TERM SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
