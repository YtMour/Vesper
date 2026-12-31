// frontend/files-smoke.mjs — M2.10 batch 3 browser proof on /files:
// favorite star + filter, PathPicker copy (file.copy through the UI),
// Esc closes a dialog, Enter submits one, batch delete with confirm.
import { chromium } from "@playwright/test";

const BASE = "http://147.125.241.159:30081";
const shot = (p, n) => p.screenshot({ path: `D:/Github/Vesper/tools/${n}.png` });

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const fail = (m) => { console.log("FAIL:", m); process.exitCode = 1; };

await page.goto(`${BASE}/login`);
await page.fill("form input:not([type=password])", "admin");
await page.fill("input[type=password]", "YMadmin159");
await page.click("button[type=submit]");
await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});

await page.goto(`${BASE}/files`);
await page.waitForSelector("text=新建", { timeout: 10000 });
await page.click("button[title='编辑路径']");
await page.fill("input.font-mono", "/opt");
await page.keyboard.press("Enter");
await page.waitForTimeout(1500);

// fixture: m210-src.txt via the new-file dialog, submitted with Enter (⑩)
await page.click("text=新建");
await page.click("text=新建文件");
await page.waitForSelector("input[placeholder='文件名']");
await page.fill("input[placeholder='文件名']", "m210-src.txt");
await page.keyboard.press("Enter"); // Enter submits the dialog
await page.waitForTimeout(2500);
console.log("enter-submits write:", (await page.locator("td:has-text('m210-src.txt')").count()) > 0 ? "YES" : "NO");

// Esc closes the mkdir dialog (⑩)
await page.click("text=新建");
await page.click("text=新建目录");
await page.waitForSelector("input[placeholder='目录名']");
await page.keyboard.press("Escape");
await page.waitForTimeout(400);
console.log("esc-closes mkdir:", (await page.locator("input[placeholder='目录名']").count()) === 0 ? "YES" : "NO");

// favorite the file (②)
const row = page.locator("tr", { hasText: "m210-src.txt" }).first();
await row.locator("button[title='收藏']").click();
await page.waitForTimeout(300);
const starOn = await row.locator("button[title='取消收藏'] svg.fill-warning").count();
console.log("star toggles on:", starOn > 0 ? "YES" : "NO");
if (starOn === 0) fail("star did not toggle");

// filter: only favorites (②)
await page.click("button:has-text('收藏')");
await page.waitForTimeout(600);
const rowsAfterFilter = await page.locator("tbody tr").count();
const hasSrc = await page.locator("td:has-text('m210-src.txt')").count();
console.log("fav filter:", rowsAfterFilter === 1 && hasSrc > 0 ? "YES (1 row)" : `NO (${rowsAfterFilter} rows)`);
await shot(page, "m210-files-favfilter");
await page.click("button:has-text('收藏')"); // filter off
await page.waitForTimeout(500);

// copy through the PathPicker (⑦ + file.copy)
await row.locator("span:text('⋯')").click();
await page.click("text=复制到…");
await page.waitForSelector("text=复制到这里", { timeout: 5000 });
console.log("picker opens: YES");
// picker starts at /opt; pick a subdir target: type /opt/m210-pick won't exist —
// copy into /opt under a new name isn't supported, so instead verify the
// exists-guard error path AND the navigate+pick flow:
//   1) pick /opt (same dir) → expect exists error toast (guard proof)
await page.click("button:has-text('复制到这里')");
await page.waitForTimeout(3000);
const errToast = await page.locator("text=目标已存在").count();
console.log("picker copy same-dir → exists guard:", errToast > 0 ? "YES" : "NO");
await shot(page, "m210-files-picker");
await page.keyboard.press("Escape"); // guard keeps the picker open — close it
await page.waitForTimeout(500);

// now the happy path: mkdir m210-pick, then move (rename-in-dir) the file into it
await page.click("text=新建");
await page.click("text=新建目录");
await page.fill("input[placeholder='目录名']", "m210-pick");
await page.click("button:has-text('创建')");
await page.waitForTimeout(2500);
await row.locator("span:text('⋯')").click();
await page.click("text=复制到…");
await page.waitForSelector("text=复制到这里");
await page.click("button:has-text('上一级')").catch(() => {});
// navigate into m210-pick
await page.click("div[role=dialog] >> text=m210-pick").catch(async () => {
  // fallback: type the path
  await page.fill("div[role=dialog] input.font-mono", "/opt/m210-pick");
  await page.keyboard.press("Enter");
});
await page.waitForTimeout(1200);
await page.click("button:has-text('复制到这里')");
await page.waitForTimeout(3000);
// copy mode: the original stays in /opt — enter m210-pick and verify the copy landed
await page.locator("tr", { hasText: "m210-pick" }).locator("td").nth(2).locator("button").click();
await page.waitForTimeout(1800);
const inSub = await page.locator("td:has-text('m210-src.txt')").count();
console.log("picker copy into subdir lands:", inSub > 0 ? "YES" : "NO");
await page.click("text=上一级");
await page.waitForTimeout(1200);

// cleanup: batch select the m210 rows → 删除 → confirm (⑥)
// m210-src.txt now lives in /opt/m210-pick; delete the dir recursively from /opt.
const boxes = page.locator("tbody input[type=checkbox]");
const n = await boxes.count();
for (let i = 0; i < n; i++) {
  const txt = await boxes.nth(i).locator("xpath=ancestor::tr").textContent();
  if (txt.includes("m210-")) await boxes.nth(i).check();
}
await page.click("button:has-text('删除')");
await page.waitForSelector("text=全部删除", { timeout: 4000 });
console.log("batch delete confirm dialog: YES");
await page.click("button:has-text('全部删除')");
await page.waitForTimeout(4000);
const left = await page.locator("td:has-text('m210-')").count();
console.log("cleanup:", left === 0 ? "YES" : `NO (${left} left)`);
await shot(page, "m210-files-smoke-done");

console.log(process.exitCode ? "FILES SMOKE: FAIL" : "FILES SMOKE: OK");
await browser.close();