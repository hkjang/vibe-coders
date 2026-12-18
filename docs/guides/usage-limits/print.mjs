// Prints guide.html to the usage limits PDF: node print.mjs <out.pdf> <version> [date]
import { readFileSync, writeFileSync, rmSync } from "node:fs";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
const require = createRequire(fileURLToPath(new URL("../../../web/package.json", import.meta.url)));
const { chromium } = require("@playwright/test");
const here = fileURLToPath(new URL(".", import.meta.url));
const [out = here + "guide.pdf", version = "dev", date = new Date().toISOString().slice(0, 10)] = process.argv.slice(2);
const built = here + "guide.built.html";
writeFileSync(built, readFileSync(here + "guide.html", "utf8").replaceAll("{{VERSION}}", version).replaceAll("{{DATE}}", date));
const browser = await chromium.launch();
const page = await browser.newPage();
await page.goto("file://" + built, { waitUntil: "networkidle" });
await page.evaluate(() => document.fonts.ready);
const missing = await page.evaluate(() => [...document.fonts].filter((f) => f.status !== "loaded").map((f) => f.family));
if (missing.length) throw new Error("fonts not loaded: " + missing.join(", ") + " (copy them into fonts/, see README.md)");
await page.pdf({ path: out, format: "A4", printBackground: true, preferCSSPageSize: true,
  displayHeaderFooter: true, headerTemplate: "<span></span>",
  footerTemplate: '<div style="width:100%;font-size:8px;color:#8a94a3;text-align:center;font-family:sans-serif"><span class="pageNumber"></span> / <span class="totalPages"></span></div>' });
await browser.close();
rmSync(built);
console.log("pdf written: " + out);
