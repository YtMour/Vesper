import { chromium } from "@playwright/test";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
await page.goto("http://147.125.241.159:30081/login");
await page.waitForTimeout(1200);
await page.screenshot({ path: "D:/Github/Vesper/tools/m213-login.png" });
await browser.close();
