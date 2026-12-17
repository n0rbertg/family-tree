// The admin area's rarer paths, in a real browser against the real server
// (invented people), both windows, Hungarian:
//
//   - the tree with its photos downloaded as a ZIP from "Importálás és
//     exportálás", then loaded through the same page into a server that
//     starts empty: the same people, families and photos (byte for byte)
//     afterwards;
//   - the tree changes between the dry run of "Módosítások visszavonása" and
//     the confirmation: nothing is done, the page says so, shows what would
//     happen now and lets the administrator decide again;
//   - the tree changes between the trash list and "Visszaadás": the photo
//     still goes back; and when the person it was going back to has been
//     taken out of the tree meanwhile, the page says so in their name and
//     shows the list as it is now;
//   - another analysis runs on the server when "Elemzés" is pressed: a real
//     429 import-busy. The page says the site is busy and when to try again,
//     keeps the chosen file, and "Próbálja újra" analyses it.
// HEIC is left out: headless Chromium cannot decode it.
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { expect, screenshot, test, type Member, type Site } from './support/app';
import type { ApiAnswer, SiteClient } from './support/client';
import { hu, pattern } from './support/texts';
import { ready } from './support/walk';

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // A closed admin window is answered 403 (the page then asks for the
  // password); the stale revision (409) and the busy server (429) are what
  // these tests cause on purpose. The browser notes each in its console.
  for (const status of ['403', '404', '409', '429']) {
    problems.allow(
      new RegExp(
        `^${status} (GET|POST) https:\\/\\/csaladfa\\.example\\.org\\/api\\/admin\\/[a-z0-9/]+$`,
      ),
    );
  }
  problems.allow(
    /^Failed to load resource: the server responded with a status of (403|404|409|429) \([^)]*\) \[https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+\]$/,
  );
});

/** Kovács János, 1939–†2010 (testdata/fixtures/small.ged). */
const FATHER = 'I6';
/** Kovács Zalán, 2023: no photo in the sample tree, nobody below him. */
const YOUNGEST = 'I41';

const heading = (page: Page) => page.getByRole('heading', { level: 1 });
const action = (page: Page, name: string) => page.locator(`[data-action="${name}"]`).first();

interface TreeModel {
  rev: number;
  persons: { id: string; uid: string }[];
  families: { id: string }[];
}
interface PersonAnswer {
  rev: number;
  person: { id: string; note: string; photos: { id: string }[] };
}

/** The first administrator, signed in on the page's browser, the admin window open. */
async function admin(site: Site, page: Page): Promise<Member> {
  const member = await site.bootstrapAdmin('Kovács Géza');
  await site.signIn(page.context(), member);
  return member;
}

const treeOf = (member: Member) => member.client.ok<TreeModel>('GET', '/api/tree');
const personOf = (member: Member, id: string) =>
  member.client.ok<PersonAnswer>('GET', `/api/people/${id}`);

async function editNote(member: Member, id: string, note: string): Promise<void> {
  const { rev } = await personOf(member, id);
  await member.client.ok('POST', `/api/people/${id}`, { rev, facts: { note } });
}

/** A picture drawn in the page, added to `person` by the page's own account. */
async function addPhoto(page: Page, person: string, colour: string): Promise<string> {
  return page.evaluate(
    async ({ person, colour }) => {
      const canvas = new OffscreenCanvas(320, 240);
      const g = canvas.getContext('2d')!;
      g.fillStyle = colour;
      g.fillRect(0, 0, 320, 120);
      g.fillStyle = '#3040b0';
      g.fillRect(0, 120, 320, 120);
      const blob = await canvas.convertToBlob({ type: 'image/jpeg', quality: 0.9 });
      const answer = await fetch(`/api/media/upload?person=${person}`, {
        method: 'POST',
        body: blob,
        headers: { 'Content-Type': 'image/jpeg', 'X-FT-Request': '1' },
      });
      return ((await answer.json()) as { photo: { id: string } }).photo.id;
    },
    { person, colour },
  );
}

/** The SHA-256 of a stored photo as the page gets it. */
async function photoHash(page: Page, id: string): Promise<string> {
  const bytes = await page.evaluate(async (id) => {
    const answer = await fetch(`/api/media/${id}`);
    return [...new Uint8Array(await answer.arrayBuffer())];
  }, id);
  return createHash('sha256').update(Buffer.from(bytes)).digest('hex');
}

/** The tree without its revision: what must be the same after a round trip. */
function canonical(tree: TreeModel): unknown {
  const byId = (a: { id: string }, b: { id: string }) => a.id.localeCompare(b.id);
  return {
    persons: [...tree.persons].sort(byId),
    families: [...tree.families].sort(byId),
  };
}

test('the tree with its photos goes out as a ZIP and comes back the same through the page', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(240_000);
  const owner = await admin(site, page);
  await page.goto('/about');
  // Two photos of two people, so the file carries pictures of its own.
  const photos: Record<string, string> = {
    [YOUNGEST]: await addPhoto(page, YOUNGEST, '#b03030'),
    [FATHER]: await addPhoto(page, FATHER, '#30a040'),
  };
  const before = await treeOf(owner);
  // Every person's photos, in their order (the sample tree has some of its own).
  const lists: Record<string, string[]> = {};
  for (const { id } of before.persons) {
    lists[id] = (await personOf(owner, id)).person.photos.map((p) => p.id);
  }
  for (const person of [YOUNGEST, FATHER]) expect(lists[person]).toContain(photos[person]);
  const all = [...new Set(Object.values(lists).flat())].sort();
  const hashes: Record<string, string> = {};
  for (const id of all) hashes[id] = await photoHash(page, id);

  // Download "A családfa a fényképekkel (ZIP)".
  await page.goto('/admin/import');
  await expect(heading(page)).toHaveText(hu('admin.section.import'));
  const downloading = page.waitForEvent('download', { timeout: 60_000 });
  await action(page, 'export-zip').click();
  const download = await downloading;
  expect(download.suggestedFilename()).toMatch(/\.zip$/);
  const zip = readFileSync(await download.path());
  expect(zip.subarray(0, 2).toString('latin1')).toBe('PK');
  // Each photo of the tree is in it, once (a name stands in its entry and in the directory).
  const inZip = [
    ...new Set(
      [...zip.toString('latin1').matchAll(/media\/([0-9a-f]{64})\.jpg/g)].map((m) => m[1]),
    ),
  ].sort();
  expect(inZip).toEqual(all);

  // A server that starts with nothing: the file is loaded through the page.
  await site.reset({ tree: null });
  const fresh = await site.bootstrapAdmin('Kovács Géza');
  await site.signIn(page.context(), fresh);
  await page.goto('/admin/import');
  await expect(heading(page)).toHaveText(hu('admin.section.import'));
  await page.locator('[data-input="import"]').setInputFiles({
    name: download.suggestedFilename(),
    mimeType: 'application/zip',
    buffer: zip,
  });
  await expect(page.locator('[data-chosen]')).toContainText(download.suggestedFilename());
  await action(page, 'analyse').click();
  await expect(page.locator('[data-plan]')).toBeVisible({ timeout: 60_000 });
  await expect(page.locator('[data-fact="format"]')).toContainText(
    pattern('hu', 'admin.import.plan.zip'),
  );
  await expect(page.locator('[data-fact="people"]')).toHaveText(
    hu('admin.import.plan.people', {
      people: before.persons.length,
      families: before.families.length,
    }),
  );
  await expect(page.locator('[data-fact="photos"]')).toContainText(
    hu('admin.import.photos.inFile', { n: all.length }),
  );
  await expect(page.locator('[data-replaces="false"]')).toHaveText(
    hu('admin.import.replaces.empty'),
  );
  await ready(page);
  await screenshot(page, testInfo, 'admin-tree-13-zip-plan');
  await action(page, 'load').click();
  const confirm = page.locator('[data-confirm]:not(dialog)');
  await expect(confirm).toContainText(hu('admin.import.confirm.empty'));
  await confirm.locator('[data-action="confirm"]').click();
  await expect(page.locator('[data-import-done]')).toHaveText(
    hu('admin.import.done', { people: before.persons.length, families: before.families.length }),
    { timeout: 60_000 },
  );

  // The same tree, the same photos with the same people, byte for byte.
  const after = await treeOf(fresh);
  expect(canonical(after)).toEqual(canonical(before));
  for (const { id } of after.persons) {
    expect(
      (await personOf(fresh, id)).person.photos.map((p) => p.id),
      id,
    ).toEqual(lists[id]);
  }
  for (const [id, hash] of Object.entries(hashes)) expect(await photoHash(page, id)).toBe(hash);
  // And the page shows them: the youngest's new photo on his page.
  await page.goto(`/person/${YOUNGEST}`);
  await expect(page.locator(`main img[src*="${photos[YOUNGEST]}"]`).first()).toBeVisible();
});

test('the tree changes between the dry run and the revert: the page says so and shows it again', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(180_000);
  const boss = await admin(site, page);
  const editor = await site.member(boss, { name: 'Fekete Ildikó', role: 'editor' });
  const notes = {
    youngest: (await personOf(boss, YOUNGEST)).person.note,
    father: (await personOf(boss, FATHER)).person.note,
  };
  await editNote(editor, YOUNGEST, 'Tévedésből írt sor.');

  await page.goto('/admin/history/revert');
  await page.locator('#revert-account').selectOption(editor.account.id);
  await page.locator('[data-since]').first().click();
  await action(page, 'dry-run').click();
  const plan = page.locator('[data-plan]');
  await expect(plan.locator('[data-reverted] [data-seq]')).toHaveCount(1);
  await action(page, 'revert').click();
  await expect(plan.locator('[data-confirm]')).toContainText(hu('admin.revert.confirm.snapshot'));

  // Meanwhile the editor changes somebody else too.
  await editNote(editor, FATHER, 'Ez is tévedés.');
  const moved = (await treeOf(boss)).rev;
  let sent = 0;
  page.on('request', (request) => {
    if (request.url().endsWith('/api/admin/history/revert')) sent += 1;
  });
  const refused = page.waitForResponse(
    (answer) => answer.url().endsWith('/api/admin/history/revert') && answer.status() === 409,
  );
  await plan.locator('[data-confirm] [data-action="confirm"]').click();
  await refused;

  // Nothing was done; the page says why and shows what would happen now:
  // both changes, and the administrator decides again.
  await expect(plan.locator('[data-moved]')).toHaveText(hu('admin.revert.moved'));
  await expect(plan.locator('[data-reverted] [data-seq]')).toHaveCount(2);
  await expect(plan).toContainText('Kovács János');
  expect((await personOf(boss, YOUNGEST)).person.note).toBe('Tévedésből írt sor.');
  expect((await treeOf(boss)).rev).toBe(moved);
  await expect(action(page, 'revert')).toBeVisible();
  await ready(page);
  await screenshot(page, testInfo, 'admin-tree-14-revert-moved');
  // The second dry run and the refusal, nothing else was sent by itself.
  expect(sent).toBe(2);

  await action(page, 'revert').click();
  await plan.locator('[data-confirm] [data-action="confirm"]').click();
  await expect(page.locator('[data-revert-done]')).toHaveText(hu('admin.revert.done', { n: 2 }));
  expect((await personOf(boss, YOUNGEST)).person.note).toBe(notes.youngest);
  expect((await personOf(boss, FATHER)).person.note).toBe(notes.father);
});

test('the tree changes between the trash list and the restore: the photo goes back, or the page says why not', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(180_000);
  const boss = await admin(site, page);
  await page.goto('/about');
  const first = await addPhoto(page, YOUNGEST, '#b03030');
  const second = await addPhoto(page, FATHER, '#30a040');
  const remove = async (person: string, photo: string) => {
    const { rev } = await personOf(boss, person);
    await boss.client.ok('POST', `/api/people/${person}/photos/remove`, { rev, photo });
  };
  await remove(YOUNGEST, first);
  await remove(FATHER, second);

  await page.goto('/admin/trash');
  await expect(heading(page)).toHaveText(hu('admin.section.trash'));
  const item = (photo: string) => page.locator(`[data-photo="${photo}"]`);
  await expect(item(first)).toContainText('Kovács Zalán');
  await expect(item(second)).toContainText('Kovács János');

  // 1. Somebody changes another person meanwhile: the photo still goes back.
  const editor = await site.member(boss, { name: 'Fekete Ildikó', role: 'editor' });
  await editNote(editor, 'I1', 'Közben írt sor.');
  const conflict = page.waitForResponse(
    (answer) => answer.url().endsWith('/api/admin/trash/restore') && answer.status() === 409,
  );
  await item(second).locator('[data-action="restore"]').click();
  await conflict;
  await expect(page.locator('[data-trash-said]')).toHaveText(
    hu('admin.trash.restored', { name: 'Kovács János' }),
  );
  expect((await personOf(boss, FATHER)).person.photos.map((p) => p.id)).toContain(second);
  await expect(item(second)).toHaveCount(0);

  // 2. The person it would go back to is taken out of the tree meanwhile.
  const { rev } = await personOf(boss, YOUNGEST);
  await boss.client.ok('POST', `/api/people/${YOUNGEST}/delete`, { rev });
  await item(first).locator('[data-action="restore"]').click();
  const gone = page.locator('[data-trash-gone]');
  await expect(gone).toHaveText(hu('admin.trash.error.personGone', { name: 'Kovács Zalán' }));
  await expect(gone).toBeFocused();
  // The list is the one of now: the photo is still there, with nobody to give it back to.
  await expect(item(first)).toBeVisible();
  await expect(item(first).locator('[data-action="restore"]')).toHaveCount(0);
  await expect(item(first)).toContainText(hu('admin.trash.noOwner'));
  await ready(page);
  await screenshot(page, testInfo, 'admin-tree-15-trash-person-gone');
});

// --- a real import-busy ------------------------------------------------------------

/** A large made-up family (Hungarian-style invented names): its analysis takes seconds. */
function largeTree(people: number): string {
  const lines = ['0 HEAD', '1 GEDC', '2 VERS 5.5.1', '2 FORM LINEAGE-LINKED', '1 CHAR UTF-8'];
  for (let i = 1; i <= people; i++) {
    const family = Math.ceil(i / 4);
    lines.push(`0 @I${i}@ INDI`, `1 NAME Ödön${i} /Bodnár/`, `1 SEX ${i % 2 ? 'M' : 'F'}`);
    lines.push('1 BIRT', `2 DATE ${1800 + (i % 200)}`);
    lines.push(i % 4 === 1 || i % 4 === 2 ? `1 FAMS @F${family}@` : `1 FAMC @F${family}@`);
  }
  for (let family = 1; family <= people / 4; family++) {
    const a = 4 * family - 3;
    lines.push(`0 @F${family}@ FAM`, `1 HUSB @I${a}@`, `1 WIFE @I${a + 1}@`);
    lines.push(`1 CHIL @I${a + 2}@`, `1 CHIL @I${a + 3}@`);
  }
  lines.push('0 TRLR', '');
  return lines.join('\n');
}

const sendFile = (client: SiteClient, body: string): Promise<ApiAnswer> =>
  client.send('POST', '/api/admin/import', body, {
    'Content-Type': 'application/x-gedcom',
    'X-FT-Request': '1',
  });

/**
 * An analysis of a large file, running on the server now: resolves once a one-line probe has been answered 429 import-busy
 * (the server analyses one file at a time), with the answer still to come.
 */
async function analysisRunning(
  other: SiteClient,
  probe: SiteClient,
): Promise<{ running: Promise<ApiAnswer> }> {
  const big = largeTree(120_000);
  for (let attempt = 0; attempt < 5; attempt++) {
    let finished = false;
    const start = Date.now();
    const running = sendFile(other, big).finally(() => {
      finished = true;
      console.log(`busy-measure: the large analysis took ${Date.now() - start} ms`);
    });
    while (!finished) {
      await new Promise((done) => setTimeout(done, 40));
      if (finished) break;
      // Not a family tree file: refused at once, holding the server for no time.
      const probed = await sendFile(probe, 'x');
      console.log(
        `busy-measure: probe at ${Date.now() - start} ms: ${probed.status} ${JSON.stringify(probed.body).slice(0, 80)}`,
      );
      const code = (probed.body as { error?: { code?: string } }).error?.code;
      // (Wrapped: an async function returning the promise itself would wait for it.)
      if (probed.status === 429 && code === 'import-busy' && !finished) return { running };
    }
    await running;
  }
  throw new Error('the large analysis never held the server');
}

test('another analysis is running: the page says the site is busy, keeps the file, and tries again', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(240_000);
  const boss = await admin(site, page);
  await page.goto('/admin/import');
  const file = {
    name: 'bodnar.ged',
    mimeType: 'application/octet-stream',
    buffer: Buffer.from(
      [
        '0 HEAD',
        '1 GEDC',
        '2 VERS 5.5.1',
        '1 CHAR UTF-8',
        '0 @I1@ INDI',
        '1 NAME Tihamér /Bodnár/',
        '0 TRLR',
        '',
      ].join('\n'),
    ),
  };
  await page.locator('[data-input="import"]').setInputFiles(file);
  await expect(page.locator('[data-chosen]')).toContainText('bodnar.ged');

  // The administrator's own other device (the Node client) analyses the large file.
  const { running } = await analysisRunning(boss.client, boss.client);
  const refused = page.waitForResponse((answer) => answer.url().endsWith('/api/admin/import'));
  const pressed = Date.now();
  await action(page, 'analyse').click();
  const answer = await refused;
  console.log(
    `busy-measure: the page's answer after ${Date.now() - pressed} ms: ${answer.status()}`,
  );
  expect(answer.status(), 'the page met the other analysis').toBe(429);
  expect(await answer.json()).toMatchObject({ error: { code: 'import-busy', retryAfter: 5 } });

  // Busy, and when to try again; the chosen file is still there.
  const problem = page.locator('[data-part="import"] [role="alert"]');
  await expect(problem).toContainText(pattern('hu', 'admin.tree.error.busy'));
  await expect(problem).toContainText('5');
  await expect(page.locator('[data-chosen]')).toContainText('bodnar.ged');
  await expect(action(page, 'analyse')).toHaveText(hu('common.retry'));
  await ready(page);
  await screenshot(page, testInfo, 'admin-tree-16-import-busy');

  // Once the other analysis is over, "Próbálja újra" analyses the same file.
  expect((await running).status).toBe(200);
  await action(page, 'analyse').click();
  await expect(page.locator('[data-plan]')).toBeVisible({ timeout: 60_000 });
  await expect(page.locator('[data-fact="people"]')).toHaveText(
    hu('admin.import.plan.people', { people: 1, families: 0 }),
  );
  await action(page, 'cancel-import').click();
  await expect(page.getByText(hu('admin.import.cancelled'))).toBeVisible();
});
