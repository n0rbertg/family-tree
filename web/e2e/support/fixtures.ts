// Small things the browser tests share that are not about the site under
// test itself (that is support/app.ts).
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type { TestInfo } from '@playwright/test';

/** Where results go: the folder `make e2e` exports. */
const OUT = process.env.E2E_OUT ?? 'test-results';

/**
 * The Content-Security-Policy the site must send, word for word. The server
 * builds its headers in internal/httpd/middleware.go; this copy is what the
 * page's real headers are compared with.
 */
export const EXPECTED_CSP =
  "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; " +
  "font-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; " +
  "frame-ancestors 'none'";

/** Saves numbers for the report: <out>/measurements/<name>.<project>.json. */
export function saveMeasurement(testInfo: TestInfo, name: string, data: unknown): void {
  const file = join(OUT, 'measurements', `${name}.${testInfo.project.name}.json`);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, `${JSON.stringify(data, null, 2)}\n`);
}
