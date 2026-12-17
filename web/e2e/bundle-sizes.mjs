// Sizes of a built page: every file under <dist>/assets, raw and gzipped.
//   node e2e/bundle-sizes.mjs <dist> <output.json>
import { existsSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { gzipSync } from 'node:zlib';

const [dist, output] = process.argv.slice(2);
if (!dist || !output) throw new Error('usage: bundle-sizes.mjs <dist> <output.json>');

const assets = join(dist, 'assets');
const files = readdirSync(assets)
  .sort()
  .map((name) => {
    const content = readFileSync(join(assets, name));
    return {
      file: `assets/${name}`,
      bytes: content.length,
      gzip: gzipSync(content, { level: 9 }).length,
    };
  });
const total = (extension) =>
  files
    .filter((f) => f.file.endsWith(extension))
    .reduce((sum, f) => ({ bytes: sum.bytes + f.bytes, gzip: sum.gzip + f.gzip }), {
      bytes: 0,
      gzip: 0,
    });
// The file index.html loads, and the chunks fetched later: the whole-tree view
// ("Mindenki a fán") must be a chunk of its own, never in the main file.
const html = existsSync(join(dist, 'index.html'))
  ? readFileSync(join(dist, 'index.html'), 'utf8')
  : '';
const entryName = /<script[^>]+src="\/(assets\/[^"]+\.js)"/.exec(html)?.[1] ?? null;
const entry = files.find((f) => f.file === entryName) ?? null;
const whole = files.find((f) => /^assets\/whole-tree-[\w-]+\.js$/.test(f.file)) ?? null;
const admin = files.find((f) => /^assets\/AdminFrame-[\w-]+\.js$/.test(f.file)) ?? null;
const problems = [];
if (entry && !whole)
  problems.push('no whole-tree chunk: the whole-tree view is not a chunk of its own');
if (entry && whole) {
  // A string only the whole-tree layout has.
  const marker = 'long-line:';
  if (readFileSync(join(dist, entry.file), 'utf8').includes(marker)) {
    problems.push(`the main file ${entry.file} holds whole-tree layout code`);
  }
  if (!readFileSync(join(dist, whole.file), 'utf8').includes(marker)) {
    problems.push(`${whole.file} does not hold the whole-tree layout`);
  }
}
const result = {
  files,
  js: total('.js'),
  css: total('.css'),
  chunks: { entry, whole, admin, problems },
};
writeFileSync(output, `${JSON.stringify(result, null, 2)}\n`);
console.log(
  `bundle: js ${result.js.bytes} bytes (${result.js.gzip} gzipped), css ${result.css.bytes} bytes`,
);
for (const [name, file] of Object.entries({ entry, whole, admin })) {
  if (file) console.log(`bundle: ${name} ${file.file} ${file.bytes} bytes (${file.gzip} gzipped)`);
}
for (const problem of problems) console.log(`bundle: ERROR ${problem}`);
if (problems.length > 0) process.exitCode = 1;
