// Last step of a browser-test run: merges the measurements the specs wrote
// (one JSON file per spec and project under <out>/measurements/) into
// <out>/results.json and lists every file of the run in <out>/run.json.
//   node e2e/finish.mjs <out> <exit code>
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { join, relative } from 'node:path';

const [out, exitCode] = process.argv.slice(2);
if (!out) throw new Error('usage: finish.mjs <out> <exit code>');

const walk = (folder) =>
  readdirSync(folder).flatMap((name) => {
    const path = join(folder, name);
    return statSync(path).isDirectory() ? walk(path) : [path];
  });

const measurements = {};
const folder = join(out, 'measurements');
if (existsSync(folder)) {
  for (const file of readdirSync(folder).sort()) {
    if (file.endsWith('.json')) {
      measurements[file.slice(0, -'.json'.length)] = JSON.parse(
        readFileSync(join(folder, file), 'utf8'),
      );
    }
  }
}
const bundleFile = join(out, 'bundle.json');
const results = {
  exitCode: Number(exitCode),
  spec: process.env.E2E_SPEC ?? '',
  project: process.env.E2E_PROJECT ?? '',
  finished: new Date().toISOString(),
  bundle: existsSync(bundleFile) ? JSON.parse(readFileSync(bundleFile, 'utf8')) : null,
  measurements,
};
writeFileSync(join(out, 'results.json'), `${JSON.stringify(results, null, 2)}\n`);

const files = walk(out)
  .map((path) => relative(out, path))
  .concat('run.json')
  .sort();
writeFileSync(
  join(out, 'run.json'),
  `${JSON.stringify({ exitCode: Number(exitCode), finished: results.finished, files }, null, 2)}\n`,
);
console.log(
  `results: ${Object.keys(measurements).length} measurement file(s), ${files.length} files`,
);
