// "Mindenki a fán" (everybody on one map): what the whole-tree view costs in script time at 4x CPU throttle, on the
// real application with the 2,000-person sample tree:
//
//   - turning the switch on: under 600 ms on the 2,000 people, under 100 ms
//     on a cut of 150 of them;
//   - a press on a card of the whole map: median under 30 ms, none over 100;
//   - dragging the map: per step of the pointer, the 95th percentile under
//     8 ms and none over 16 ms.
//
// Measured as the usual view's re-centre time is (under 100 ms at 4x CPU
// throttle): ScriptDuration of CDP Performance.getMetrics, which counts the page's own
// script and not the test's. Time on this two-core host is wall-clock on a
// shared machine: around every measurement a fixed reference loop is timed
// and the load average is written down, so that a number taken while other
// work ran can be told apart. Results: $E2E_OUT/measurements/whole-*.json.
// Judge these on a quiet host (load average under 2), as the re-centre time
// is judged.
import { readFileSync } from 'node:fs';
import type { CDPSession, Page, TestInfo } from '@playwright/test';
import type { ViewModel } from '../src/lib/tree/model';
import { expect, screenshot, test } from './support/app';
import { saveMeasurement } from './support/fixtures';
import {
  cardsOnScreen,
  closeViewSheet,
  everyoneBox,
  everyoneLabel,
  isPhone,
  median,
  openViewSheet,
  round,
  settleView,
  wholeRuns,
} from './support/tree';
import { hu } from './support/texts';
import { HOME, focused, ready, signIn } from './support/walk';

const CHUNK = /\/assets\/whole-tree-[\w-]+\.js$/;
const THROTTLE = 4;

function loadAverage(): string {
  try {
    return readFileSync('/proc/loadavg', 'utf8').trim();
  } catch {
    return 'n/a';
  }
}

function percentile(values: readonly number[], share: number): number {
  const sorted = [...values].sort((a, b) => a - b);
  if (sorted.length === 0) return NaN;
  return sorted[Math.min(sorted.length - 1, Math.ceil(share * sorted.length) - 1)] ?? NaN;
}

/** The page's script time, and a reference loop to see how busy the machine is. */
async function meter(page: Page) {
  const client: CDPSession = await page.context().newCDPSession(page);
  await client.send('Performance.enable');
  const script = async (): Promise<number> => {
    const result = await client.send('Performance.getMetrics');
    return (result.metrics.find((m) => m.name === 'ScriptDuration')?.value ?? 0) * 1000;
  };
  // In a timer of the page, so that it counts as the page's script.
  const reference = async (): Promise<number> => {
    const before = await script();
    await page.evaluate(
      () =>
        new Promise<number>((resolve) => {
          setTimeout(() => {
            let sum = 0;
            for (let i = 0; i < 3e6; i++) sum += Math.sqrt(i);
            resolve(sum);
          }, 0);
        }),
    );
    return round((await script()) - before, 2);
  };
  return {
    script,
    reference,
    throttle: (rate: number) => client.send('Emulation.setCPUThrottlingRate', { rate }),
  };
}

/** Opens the tree of the home person, with the whole-tree code already fetched. */
async function openWithChunk(page: Page, testInfo: TestInfo): Promise<void> {
  await page.goto('/');
  await expect(focused(page)).toHaveAttribute('data-person', HOME);
  await ready(page);
  // Somebody reaching for the switch: the sheet (phone) or a pointer over it.
  if (isPhone(testInfo)) await openViewSheet(page);
  else await everyoneLabel(page).hover();
  await page.waitForFunction(
    (source) =>
      performance
        .getEntriesByType('resource')
        .some((entry) => new RegExp(source).test(new URL(entry.name).pathname)),
    CHUNK.source,
  );
  await page.waitForLoadState('networkidle');
  await settleView(page);
}

/**
 * The script time from a press on the switch until the whole map is on the
 * screen and at rest, at 4x throttle, `rounds` times on a freshly loaded page.
 */
async function measureSwitchOn(
  page: Page,
  testInfo: TestInfo,
  rounds: number,
  people: number,
): Promise<{ scriptMs: number[]; reference: number[][]; load: string[]; rebuild: number }> {
  const m = await meter(page);
  const scriptMs: number[] = [];
  const reference: number[][] = [];
  const load: string[] = [];
  for (let i = 0; i < rounds; i++) {
    await openWithChunk(page, testInfo);
    await expect(everyoneBox(page)).not.toBeChecked();
    await m.throttle(THROTTLE);
    const before = await m.reference();
    const start = await m.script();
    await everyoneLabel(page).locator('span').click();
    await page.locator('.tree[data-focus][data-whole]').waitFor({ timeout: 60_000 });
    await settleView(page);
    // The fade of the new cards (0.3 s) and whatever follows the press.
    await page.waitForTimeout(800);
    scriptMs.push(round((await m.script()) - start, 2));
    const after = await m.reference();
    await m.throttle(1);
    reference.push([before, after]);
    load.push(loadAverage());
    await expect(page.locator('.tree[data-focus] .whole-note')).toHaveText(
      hu('tree.everyone.shown', { n: people }),
    );
    await closeViewSheet(page);
    // Back to the usual view for the next round (the visit remembers the switch).
    await openViewSheet(page);
    await everyoneLabel(page).locator('span').click();
    await page.locator('.tree[data-focus]:not([data-whole])').waitFor();
    await closeViewSheet(page);
  }
  // Unthrottled, the same reference loop: how much the throttle multiplies.
  const rebuild = Math.min(await m.reference(), await m.reference(), await m.reference());
  return { scriptMs, reference, load, rebuild };
}

/** The first `size` people reached from `start` (breadth first, in id order), as in whole/testing.ts. */
function cutModel(model: ViewModel, start: string, size: number): ViewModel {
  const persons = new Map(model.persons.map((p) => [p.id, p]));
  const families = new Map(model.families.map((f) => [f.id, f]));
  const kept = new Set<string>([start]);
  const queue = [start];
  for (let k = 0; k < queue.length && kept.size < size; k++) {
    const person = persons.get(queue[k]!)!;
    const next: string[] = [];
    for (const familyId of [...person.famc, ...person.fams]) {
      const family = families.get(familyId);
      if (!family) continue;
      for (const id of [...family.partners, ...family.children]) {
        if (id !== null && persons.has(id)) next.push(id);
      }
    }
    for (const id of next.sort()) {
      if (kept.size >= size) break;
      if (!kept.has(id)) {
        kept.add(id);
        queue.push(id);
      }
    }
  }
  const keptFamilies = model.families
    .map((family) => ({
      ...family,
      partners: family.partners.map((id) => (id !== null && kept.has(id) ? id : null)) as [
        string | null,
        string | null,
      ],
      children: family.children.filter((id) => kept.has(id)),
    }))
    .filter((family) => family.children.length + family.partners.filter((id) => id).length > 0);
  const familyIds = new Set(keptFamilies.map((family) => family.id));
  return {
    ...model,
    persons: model.persons
      .filter((p) => kept.has(p.id))
      .map((p) => ({
        ...p,
        famc: p.famc.filter((f) => familyIds.has(f)),
        fams: p.fams.filter((f) => familyIds.has(f)),
      })),
    families: keptFamilies,
  };
}

function summary(values: readonly number[]) {
  return {
    median: round(median(values), 2),
    p95: round(percentile(values, 0.95), 2),
    max: round(Math.max(...values), 2),
    count: values.length,
  };
}

/**
 * Presses 16 different cards one after the other, each at 4x throttle,
 * and measures the script time of each from before the click until 1.1 s
 * later: the glide (0.5 s), the new address, the side panel (the peek bar
 * on a phone) and its request for the person.
 */
async function measurePresses(page: Page, testInfo: TestInfo, whole: boolean) {
  await openWithChunk(page, testInfo);
  if (whole) {
    await everyoneLabel(page).locator('span').click();
    await page.locator('.tree[data-focus][data-whole]').waitFor({ timeout: 60_000 });
  }
  await closeViewSheet(page);
  await settleView(page);
  const runs = await wholeRuns(page);
  const m = await meter(page);
  const pressed = new Set<string>([HOME]);
  const samples: { id: string; scriptMs: number; reference: number[]; load: string }[] = [];
  for (let i = 0; i < 16; i++) {
    const shown = await cardsOnScreen(page);
    const target =
      shown.find((c) => c.kind === 'card' && c.inView && !c.focus && !pressed.has(c.id)) ??
      shown.find((c) => c.kind === 'card' && c.inView && !c.focus);
    if (!target) throw new Error('no other card in view');
    pressed.add(target.id);
    await m.throttle(THROTTLE);
    const before = await m.reference();
    const start = await m.script();
    await page.mouse.click((target.left + target.right) / 2, (target.top + target.bottom) / 2);
    await page.waitForTimeout(1100);
    const scriptMs = round((await m.script()) - start, 2);
    const after = await m.reference();
    await m.throttle(1);
    await expect(focused(page)).toHaveAttribute('data-person', target.id);
    await settleView(page);
    await page.waitForLoadState('networkidle');
    samples.push({ id: target.id, scriptMs, reference: [before, after], load: loadAverage() });
  }
  expect(await wholeRuns(page), 'a press lays nothing out').toBe(runs);
  const values = samples.map((s) => s.scriptMs);
  const stats = summary(values);
  saveMeasurement(testInfo, whole ? 'whole-press-big' : 'usual-press-big', {
    ...(whole ? { limitMs: { median: 30, max: 100 } } : { criterion: false }),
    throttle: THROTTLE,
    method:
      'ScriptDuration from before a click on a card until 1.1 s later (the 0.5 s glide, the ' +
      'address, the side panel or peek bar and its request), 16 different people',
    ...stats,
    samples,
  });
  return { stats, values, samples };
}

test.describe('the whole tree: what it costs at 4x CPU throttle', () => {
  test.use({ tree: 'big' });

  test.beforeEach(({ problems }) => {
    // A photo still on its way when the view moves on is cancelled by the browser.
    problems.allow(
      /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
    );
  });

  test('turning it on for the 2,000 people takes under 600 ms of script', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(600_000);
    await signIn(site, page);
    const result = await measureSwitchOn(page, testInfo, 3, 2000);
    const value = median(result.scriptMs);
    saveMeasurement(testInfo, 'whole-switch-on-big', {
      limitMs: 600,
      throttle: THROTTLE,
      method:
        'ScriptDuration from before the press on "Mindenki a fán" until the map rests plus 0.8 s; ' +
        'chunk already fetched; three freshly loaded pages, the median counts',
      scriptMs: result.scriptMs,
      medianMs: value,
      maxMs: Math.max(...result.scriptMs),
      referenceLoopMs: { throttled: result.reference, unthrottledMin: result.rebuild },
      loadAverage: result.load,
    });
    console.log(
      `[whole-timing] ${testInfo.project.name} switch-on, 2,000 people: ${result.scriptMs.join(', ')} ms ` +
        `(reference ${JSON.stringify(result.reference)} / ${result.rebuild} unthrottled; load ${result.load.join(' | ')})`,
    );
    expect(value, `switch-on script ms, median of ${result.scriptMs.join(', ')}`).toBeLessThan(600);
  });

  test('turning it on for a cut of 150 people takes under 100 ms of script', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(300_000);
    const { admin } = await signIn(site, page);
    // The page gets a tree of 150 of the 2,000 (as the layout's own test cuts it).
    const cut = cutModel(await admin.client.ok<ViewModel>('GET', '/api/tree'), HOME, 150);
    expect(cut.persons.length).toBe(150);
    await page.route('**/api/tree', (route) =>
      route.fulfill({ status: 200, json: cut, headers: { ETag: '"cut-150"' } }),
    );
    const result = await measureSwitchOn(page, testInfo, 3, 150);
    const value = median(result.scriptMs);
    saveMeasurement(testInfo, 'whole-switch-on-cut150', {
      limitMs: 100,
      throttle: THROTTLE,
      scriptMs: result.scriptMs,
      medianMs: value,
      maxMs: Math.max(...result.scriptMs),
      referenceLoopMs: { throttled: result.reference, unthrottledMin: result.rebuild },
      loadAverage: result.load,
    });
    console.log(
      `[whole-timing] ${testInfo.project.name} switch-on, 150 people: ${result.scriptMs.join(', ')} ms ` +
        `(reference ${JSON.stringify(result.reference)} / ${result.rebuild} unthrottled; load ${result.load.join(' | ')})`,
    );
    expect(value, `switch-on script ms, median of ${result.scriptMs.join(', ')}`).toBeLessThan(100);
  });

  test('a press on a card: median under 30 ms, none over 100 ms; nothing laid out again', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(600_000);
    await signIn(site, page);
    const { stats, values, samples } = await measurePresses(page, testInfo, true);
    console.log(
      `[whole-timing] ${testInfo.project.name} press: median ${stats.median} ms, max ${stats.max} ms ` +
        `(${values.join(', ')}); load ${samples[0]?.load} .. ${samples.at(-1)?.load}`,
    );
    expect(stats.median, `press script ms: ${values.join(', ')}`).toBeLessThan(30);
    expect(stats.max, `press script ms: ${values.join(', ')}`).toBeLessThan(100);
  });

  test('for the record: a press in the usual view, measured the same way (not a criterion)', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(600_000);
    await signIn(site, page);
    const { stats, values, samples } = await measurePresses(page, testInfo, false);
    console.log(
      `[whole-timing] ${testInfo.project.name} press in the usual view: median ${stats.median} ms, ` +
        `max ${stats.max} ms (${values.join(', ')}); load ${samples[0]?.load} .. ${samples.at(-1)?.load}`,
    );
  });

  test('dragging the map: per step p95 under 8 ms, none over 16 ms of script', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(600_000);
    await signIn(site, page);
    await openWithChunk(page, testInfo);
    await everyoneLabel(page).locator('span').click();
    await page.locator('.tree[data-focus][data-whole]').waitFor({ timeout: 60_000 });
    await closeViewSheet(page);
    await settleView(page);
    const runs = await wholeRuns(page);
    const m = await meter(page);
    const stage = (await page.locator('.tree[data-focus] .stage').boundingBox())!;
    const y = stage.y + stage.height / 2;
    // Steps of 16 px: a finger or a mouse at 60 frames a second moving about
    // 1,000 px a second, which is a brisk drag.
    const STEP = 16;
    const steps: number[] = [];
    const references: number[] = [];
    let dragged: number;
    await m.throttle(THROTTLE);
    references.push(await m.reference());
    for (const direction of [-1, 1] as const) {
      dragged = 0;
      while (dragged < 3000) {
        const from = direction < 0 ? stage.x + stage.width - 20 : stage.x + 20;
        const to = direction < 0 ? stage.x + 20 : stage.x + stage.width - 20;
        await page.mouse.move(from, y);
        await page.mouse.down();
        for (
          let x = from + direction * STEP;
          direction < 0 ? x > to : x < to;
          x += direction * STEP
        ) {
          const start = await m.script();
          await page.mouse.move(x, y);
          // One frame of the page, as at 60 frames a second.
          await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => done(null))));
          steps.push(round((await m.script()) - start, 2));
        }
        await page.mouse.up();
        dragged += Math.abs(to - from);
      }
    }
    references.push(await m.reference());
    await m.throttle(1);
    expect(await wholeRuns(page), 'dragging lays nothing out').toBe(runs);
    const stats = summary(steps);
    saveMeasurement(testInfo, 'whole-drag-big', {
      limitMs: { p95: 8, max: 16 },
      throttle: THROTTLE,
      method:
        'ScriptDuration of each 16 px step of a mouse drag (the move and one animation frame), ' +
        '3,000 px to the left and 3,000 px back',
      ...stats,
      referenceLoopMs: references,
      loadAverage: loadAverage(),
      slowest: [...steps].sort((a, b) => b - a).slice(0, 20),
    });
    console.log(
      `[whole-timing] ${testInfo.project.name} drag: ${stats.count} steps, median ${stats.median}, ` +
        `p95 ${stats.p95}, max ${stats.max} ms; reference ${references.join(', ')}; load ${loadAverage()}`,
    );
    await screenshot(page, testInfo, 'whole-timing-drag');
    expect(stats.p95, 'p95 of the script per drag step').toBeLessThan(8);
    expect(
      stats.max,
      `slowest steps: ${[...steps]
        .sort((a, b) => b - a)
        .slice(0, 10)
        .join(', ')}`,
    ).toBeLessThan(16);
  });
});
