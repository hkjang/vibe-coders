// Builds a console guide PDF from its HTML source and the captures in shots/.
//   node build.mjs <user-guide.html|admin-guide.html> <out.pdf> [version]
//
// Each <figure class="shot" data-shot="NAME" ...> becomes a cropped, downscaled JPEG
// with numbered marks drawn over it:
//   data-shot="u05-keys"           shots/u05-keys.png (1280 CSS px wide, captured at 2x)
//   data-crop="x,y,w,h"            crop in CSS px of the capture (default: whole image)
//   data-marks="x,y;x,y"           numbered marks ①②… at CSS px of the capture
//   class="shot mid|narrow|small|tiny"  printed width (default: full text width)
//   style="…"                      kept on the figure (e.g. a custom width)
// The figure's own <figcaption> is kept. {{VERSION}} and {{DATE}} are filled in.
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync, existsSync, statSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const require = createRequire(fileURLToPath(new URL("../../../web/package.json", import.meta.url)));
const { chromium } = require("@playwright/test");

const here = path.dirname(fileURLToPath(import.meta.url));
const [source, outPdf, version = "v0.86.190"] = process.argv.slice(2);
if (!source || !outPdf) {
  console.error("usage: node build.mjs <guide.html> <out.pdf> [version]");
  process.exit(2);
}
const shotsDir = path.join(here, "shots");
const buildDir = path.join(here, "build", path.basename(source, ".html"));
mkdirSync(buildDir, { recursive: true });

// Printed widths (mm) by figure class, to size the JPEG at about 190 dpi.
const printedMM = { "": 180, mid: 144, narrow: 112, small: 83, tiny: 65 };
const DPI = 190;
const QUALITY = 0.8;

let html = readFileSync(path.join(here, source), "utf8");
// <!-- include: part.html --> pulls in another source file (a guide written in parts).
html = html.replace(/<!-- include: ([\w.-]+) -->/g, (_, name) => {
  const file = path.join(here, name);
  if (process.env.GUIDE_SKIP_INCLUDES === "1") return "";
  if (existsSync(file)) return readFileSync(file, "utf8");
  console.warn(`warning: ${name} does not exist yet; building without it`);
  return "";
});
const css = readFileSync(path.join(here, "guide.css"), "utf8");
html = html.replace('<link rel="stylesheet" href="guide.css">', `<style>\n${css}\n</style>`);

const today = new Date();
const date = `${today.getFullYear()}년 ${today.getMonth() + 1}월 ${today.getDate()}일`;
html = html.replaceAll("{{VERSION}}", version).replaceAll("{{DATE}}", date);

const figureRe = /<figure class="shot([^"]*)"([^>]*)>([\s\S]*?)<\/figure>/g;
const attr = (attrs, name) => (attrs.match(new RegExp(`data-${name}="([^"]*)"`)) ?? [])[1];
const figures = [];
html = html.replace(figureRe, (whole, classes, attrs, inner) => {
  const shot = attr(attrs, "shot");
  if (!shot) return whole;
  const file = path.join(shotsDir, `${shot}.png`);
  if (!existsSync(file)) throw new Error(`missing capture ${shot}.png`);
  const size = classes.trim().split(/\s+/).find((c) => c in printedMM) ?? "";
  const crop = attr(attrs, "crop")?.split(",").map(Number);
  const marks = (attr(attrs, "marks") ?? "")
    .split(";")
    .filter(Boolean)
    .map((pair) => pair.split(",").map(Number));
  const id = `${shot}-${figures.length}`;
  figures.push({ id, file, crop, size, style: (attrs.match(/\sstyle="([^"]*)"/) ?? [])[1] ?? "" });
  return `<figure class="shot${classes}" data-built="${id}" data-marks="${marks.map((m) => m.join(",")).join(";")}">${inner}</figure>`;
});

const browser = await chromium.launch();
const page = await browser.newPage();
const crops = {};
let bytes = 0;
for (const figure of figures) {
  const targetWidth = Math.round((printedMM[figure.size] / 25.4) * DPI);
  const result = await page.evaluate(
    async ({ url, crop, targetWidth, quality }) => {
      const img = new Image();
      img.src = url;
      await img.decode();
      const ratio = img.naturalWidth / 1280; // captures are 1280 CSS px wide
      const [x, y, w, h] = crop ?? [0, 0, 1280, img.naturalHeight / ratio];
      const sw = Math.min(w, 1280 - x) * ratio;
      const sh = Math.min(h, img.naturalHeight / ratio - y) * ratio;
      const scale = Math.min(1, targetWidth / sw);
      const canvas = document.createElement("canvas");
      canvas.width = Math.round(sw * scale);
      canvas.height = Math.round(sh * scale);
      const ctx = canvas.getContext("2d");
      ctx.imageSmoothingQuality = "high";
      ctx.drawImage(img, x * ratio, y * ratio, sw, sh, 0, 0, canvas.width, canvas.height);
      return { data: canvas.toDataURL("image/jpeg", quality), cssW: sw / ratio, cssH: sh / ratio, x, y };
    },
    { url: "data:image/png;base64," + readFileSync(figure.file).toString("base64"), crop: figure.crop, targetWidth, quality: QUALITY },
  );
  const out = path.join(buildDir, `${figure.id}.jpg`);
  writeFileSync(out, Buffer.from(result.data.split(",")[1], "base64"));
  bytes += statSync(out).size;
  crops[figure.id] = { ...result, out };
}

html = html.replace(/<figure class="shot([^"]*)" data-built="([^"]*)" data-marks="([^"]*)">([\s\S]*?)<\/figure>/g, (_, classes, id, marks, inner) => {
  const c = crops[id];
  const dots = marks
    .split(";")
    .filter(Boolean)
    .map((pair, index) => {
      const [mx, my] = pair.split(",").map(Number);
      const left = ((mx - c.x) / c.cssW) * 100;
      const top = ((my - c.y) / c.cssH) * 100;
      if (left < 0 || left > 100 || top < 0 || top > 100) throw new Error(`mark ${index + 1} of ${id} is outside the crop`);
      return `<span class="mark" style="left:${left.toFixed(2)}%;top:${top.toFixed(2)}%">${index + 1}</span>`;
    })
    .join("");
  const style = figures.find((f) => f.id === id)?.style;
  return `<figure class="shot${classes}"${style ? ` style="${style}"` : ""}><div class="frame"><img src="${path.relative(here, c.out)}" alt="">${dots}</div>${inner.trim()}</figure>`;
});
if (html.includes("{{")) throw new Error("unfilled placeholder near " + html.slice(html.indexOf("{{"), html.indexOf("{{") + 40));

const built = path.join(here, source.replace(/\.html$/, ".built.html"));
writeFileSync(built, html);
await page.goto("file://" + built, { waitUntil: "networkidle" });
await page.evaluate(() => document.fonts.ready);
const title = await page.title();
await page.pdf({
  path: outPdf,
  format: "A4",
  printBackground: true,
  preferCSSPageSize: true,
  displayHeaderFooter: true,
  headerTemplate: "<span></span>",
  footerTemplate: `<div style="width:100%;font-size:7.5px;color:#8a94a3;padding:0 15mm;display:flex;justify-content:space-between;font-family:sans-serif"><span>${title}</span><span><span class="pageNumber"></span> / <span class="totalPages"></span></span></div>`,
});
await browser.close();
console.log(`pdf written: ${outPdf} (${figures.length} figures, ${(bytes / 1024 / 1024).toFixed(2)} MB of images)`);
