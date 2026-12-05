import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { gzipSync } from 'node:zlib';

const assetsDir = resolve(import.meta.dirname, '../../web/assets');
const maxJsGzipKB = Number(process.env.BUNDLE_MAX_JS_GZIP_KB || 250);
const maxCssGzipKB = Number(process.env.BUNDLE_MAX_CSS_GZIP_KB || 40);

let files;
try {
  files = readdirSync(assetsDir);
} catch (err) {
  console.error(
    `Could not read ${assetsDir}. Run "bun run --cwd frontend build" first.`,
  );
  process.exit(1);
}

let jsRaw = 0;
let jsGzip = 0;
let cssRaw = 0;
let cssGzip = 0;

for (const name of files.sort()) {
  const full = join(assetsDir, name);
  if (!statSync(full).isFile()) continue;
  const buf = readFileSync(full);
  const gz = gzipSync(buf).length;
  if (name.endsWith('.js')) {
    jsRaw += buf.length;
    jsGzip += gz;
  } else if (name.endsWith('.css')) {
    cssRaw += buf.length;
    cssGzip += gz;
  }
}

const kb = (bytes) => (bytes / 1024).toFixed(1);
console.log(
  `Bundle sizes: JS ${kb(jsRaw)} KB raw / ${kb(jsGzip)} KB gzip (budget <= ${maxJsGzipKB} KB) | CSS ${kb(cssRaw)} KB raw / ${kb(cssGzip)} KB gzip (budget <= ${maxCssGzipKB} KB)`,
);

let failed = false;
if (jsGzip / 1024 > maxJsGzipKB) {
  console.error(
    `FAIL: JS gzip size ${kb(jsGzip)} KB exceeds budget of ${maxJsGzipKB} KB`,
  );
  failed = true;
}
if (cssGzip / 1024 > maxCssGzipKB) {
  console.error(
    `FAIL: CSS gzip size ${kb(cssGzip)} KB exceeds budget of ${maxCssGzipKB} KB`,
  );
  failed = true;
}
if (failed) process.exit(1);
