// The second half of the admin area, in a real browser against the real server, both windows,
// Hungarian:
//
//   - the tree downloaded as GEDCOM, and the bytes are the tree;
//   - a small GEDCOM made by the test loaded through "Elemzés" and the
//     confirmation (and once given up with Mégse): the new tree is on the
//     page, and another family member's open page takes it when it comes
//     back to the front; the kept state from before the import restored,
//     and the old tree is back;
//   - an editor's two changes taken back by account, the dry run first;
//     the history and the audit log say it in words;
//   - a removed photo found in the trash, given back, removed again and
//     deleted for good;
//   - the storage and status pages show the server's numbers;
//   - a tree file broken on purpose: every administrator sees the banner,
//     the repair screen says what is wrong, "Javítás" mends it; a viewer
//     keeps the read-only sentence.
// Everything is read back from the server. Invented people only. Every page
// is watched for CSP violations, console errors and failed requests
// (support/app.ts). Screenshots go to $E2E_OUT/screenshots/admin-tree-*.
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Page } from '@playwright/test';
import {
  ADMIN_PASSWORD,
  expect,
  expectComfortable,
  screenshot,
  test,
  type Member,
  type Site,
} from './support/app';
import { auditScreen } from './support/measure';
import { ORIGIN } from './support/settings';
import { hu } from './support/texts';
import { ready } from './support/walk';

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // An action that meets a closed admin window is answered 403
  // step-up-required: that is how the page learns to ask for the password.
  problems.allow(/^403 (GET|POST) https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+$/);
  problems.allow(
    /^Failed to load resource: the server responded with a status of 403 \(Forbidden\) \[https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+\]$/,
  );
});

/** Kovács János, 1939–†2010 (testdata/fixtures/small.ged). */
const FATHER = 'I6';
/** Kovács Zalán, 2023: no photo in the sample tree. */
const YOUNGEST = 'I41';

const heading = (page: Page) => page.getByRole('heading', { level: 1 });
const prompt = (page: Page) => page.locator('form[data-prompt]');
const action = (page: Page, name: string) => page.locator(`[data-action="${name}"]`).first();

interface TreeModel {
  rev: number;
  persons: { id: string }[];
  families: { id: string }[];
}
interface PersonAnswer {
  rev: number;
  person: { id: string; given: string; surname: string; note: string; photos: { id: string }[] };
}
interface Change {
  seq: number;
  rev: number;
}

/** The first administrator, signed in on the page's browser, the admin window open. */
async function admin(site: Site, page: Page): Promise<Member> {
  const member = await site.bootstrapAdmin('Kovács Géza');
  await site.signIn(page.context(), member);
  return member;
}

/** Closes the admin window, as a real visit starts. */
async function closeWindow(member: Member): Promise<void> {
  await member.client.ok('POST', '/api/admin/stepup/end');
}

async function enterPassword(page: Page): Promise<void> {
  await expect(prompt(page)).toBeVisible();
  await page.locator('#admin-password').fill(ADMIN_PASSWORD);
  await prompt(page).locator('button[type="submit"]').click();
  await expect(prompt(page)).toHaveCount(0);
}

const treeOf = (member: Member) => member.client.ok<TreeModel>('GET', '/api/tree');
const personOf = (member: Member, id: string) =>
  member.client.ok<PersonAnswer>('GET', `/api/people/${id}`);

async function editNote(member: Member, id: string, note: string): Promise<Change> {
  const { rev } = await personOf(member, id);
  return member.client.ok<Change>('POST', `/api/people/${id}`, { rev, facts: { note } });
}

/** Every screen of this step: comfortable on both windows, no problem found by the audit. */
async function measured(page: Page, name: string, testInfo: Parameters<typeof screenshot>[1]) {
  await ready(page);
  await expectComfortable(page);
  const audit = await auditScreen(page, name, { maxStops: 120 });
  expect.soft(audit.problems, name).toEqual([]);
  await screenshot(page, testInfo, name);
}

/** A small family made up by the test: no _UID (the import gives them), CRLF, no trailer. */
const NEW_TREE = [
  '0 HEAD',
  '1 SOUR TESZTPROGRAM',
  '2 VERS 2.1',
  '1 GEDC',
  '2 VERS 5.5.1',
  '2 FORM LINEAGE-LINKED',
  '1 CHAR UTF-8',
  '0 @I1@ INDI',
  '1 NAME Tihamér /Bodnár/',
  '1 SEX M',
  '1 BIRT',
  '2 DATE 4 MAY 1950',
  '1 FAMS @F1@',
  '0 @I2@ INDI',
  '1 NAME Aranka /Kiss/',
  '1 SEX F',
  '1 FAMS @F1@',
  '0 @I3@ INDI',
  '1 NAME Csongor /Bodnár/',
  '1 SEX M',
  '1 BIRT',
  '2 DATE 1979',
  '1 FAMC @F1@',
  '0 @F1@ FAM',
  '1 HUSB @I1@',
  '1 WIFE @I2@',
  '1 CHIL @I3@',
  '',
].join('\r\n');

test('the tree is downloaded, replaced from a file, and the old one restored', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(240_000);
  const boss = await admin(site, page);
  const before = await treeOf(boss);

  // Another family member has the tree open on their own device.
  const viewer = await site.member(boss, { name: 'Pintér Bori', role: 'viewer' });
  await closeWindow(boss);
  const other = await site.newDevice();
  await site.signIn(other.context(), viewer);
  await other.goto('/');
  await ready(other);
  await expect(other.locator('.tree[data-focus] a.card').first()).toBeVisible();

  // From the admin home to "Importálás és exportálás".
  await page.goto('/admin');
  await page.locator('[data-section="import"] a').first().click();
  await expect(page).toHaveURL(`${ORIGIN}/admin/import`);
  await expect(heading(page)).toHaveText(hu('admin.section.import'));
  await expect(page.getByText(hu('admin.export.ged.hint'))).toBeVisible();

  // Download: the window is closed, so the password first, then the file.
  const downloading = page.waitForEvent('download', { timeout: 60_000 });
  await action(page, 'export-ged').click();
  await enterPassword(page);
  const download = await downloading;
  expect(download.suggestedFilename()).toMatch(/^csaladfa-\d{4}-\d{2}-\d{2}\.ged$/);
  const ged = readFileSync(await download.path(), 'utf8');
  expect(ged.startsWith('0 HEAD')).toBe(true);
  expect(ged.trimEnd().endsWith('0 TRLR')).toBe(true);
  const people = [...ged.matchAll(/^0 @([^@]+)@ INDI\r?$/gm)].map((m) => m[1]);
  const families = [...ged.matchAll(/^0 @([^@]+)@ FAM\r?$/gm)].map((m) => m[1]);
  expect(people.sort()).toEqual(before.persons.map((p) => p.id).sort());
  expect(families.sort()).toEqual(before.families.map((f) => f.id).sort());
  expect(ged).toContain('1 NAME János /Kovács/');
  await measured(page, 'admin-tree-01-import', testInfo);

  // A file is chosen and analysed; Mégse gives it up and nothing changes.
  const input = page.locator('[data-input="import"]');
  const file = {
    name: 'bodnar.ged',
    mimeType: 'application/octet-stream',
    buffer: Buffer.from(NEW_TREE),
  };
  await input.setInputFiles(file);
  await expect(page.locator('[data-chosen]')).toContainText('bodnar.ged');
  await action(page, 'analyse').click();
  await expect(page.locator('[data-plan]')).toBeVisible({ timeout: 60_000 });
  await expect(page.locator('[data-fact="people"]')).toHaveText(
    hu('admin.import.plan.people', { people: 3, families: 1 }),
  );
  await expect(page.locator('[data-repair="uid-added"]')).toBeVisible();
  await expect(page.locator('[data-replaces="true"]')).toHaveText(
    hu('admin.import.replaces', {
      people: before.persons.length,
      families: before.families.length,
    }),
  );
  await measured(page, 'admin-tree-02-plan', testInfo);
  await action(page, 'cancel-import').click();
  await expect(page.getByText(hu('admin.import.cancelled'))).toBeVisible();
  expect((await treeOf(boss)).rev).toBe(before.rev);

  // Again, and this time loaded.
  await input.setInputFiles(file);
  await action(page, 'analyse').click();
  await expect(page.locator('[data-plan]')).toBeVisible({ timeout: 60_000 });
  await action(page, 'load').click();
  const confirm = page.locator('[data-confirm]:not(dialog)');
  await expect(confirm).toContainText(
    hu('admin.import.confirm.replaces', {
      people: before.persons.length,
      families: before.families.length,
    }),
  );
  await expect(confirm).toContainText(hu('admin.import.confirm.snapshot'));
  await measured(page, 'admin-tree-03-confirm', testInfo);
  await confirm.locator('[data-action="confirm"]').click();
  await expect(page.locator('[data-import-done]')).toHaveText(
    hu('admin.import.done', { people: 3, families: 1 }),
    { timeout: 60_000 },
  );
  const after = await treeOf(boss);
  expect(after.persons).toHaveLength(3);
  expect(after.rev).toBeGreaterThan(before.rev);
  const imported = await personOf(boss, after.persons[0]!.id);
  expect(['Tihamér', 'Aranka', 'Csongor']).toContain(imported.person.given);

  // The new tree on this page, and on the other device once it is looked at again.
  await action(page, 'open-tree').click();
  await expect(page.locator('.tree[data-focus] a.card', { hasText: 'Tihamér' })).toBeVisible();
  await other.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(other.locator('.tree[data-focus] a.card', { hasText: 'Tihamér' })).toBeVisible({
    timeout: 30_000,
  });

  // The state from before the import, restored from "Mentett állapotok".
  await page.goto('/admin/history/snapshots');
  await expect(heading(page)).toHaveText(hu('admin.snapshots.title'));
  const kept = page.locator('[data-snapshot][data-reason="import"]').first();
  await expect(kept).toContainText(hu('admin.snapshots.cause.import'));
  await kept.locator('[data-action="restore"]').click();
  await expect(kept.locator('[data-confirm]')).toContainText(hu('admin.snapshots.confirm.since'));
  await expect(kept.locator('[data-action="confirm"]')).toBeDisabled();
  await kept.locator('[data-field="understood"]').check();
  await measured(page, 'admin-tree-04-restore', testInfo);
  await kept.locator('[data-action="confirm"]').click();
  await expect(page.locator('[data-restored]')).toBeVisible({ timeout: 60_000 });
  const restored = await treeOf(boss);
  expect(restored.persons.map((p) => p.id).sort()).toEqual(before.persons.map((p) => p.id).sort());
  expect(restored.rev).toBeGreaterThan(after.rev);
  expect((await personOf(boss, FATHER)).person.given).toBe('János');
  await other.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(other.locator('.tree[data-focus] a.card', { hasText: 'Tihamér' })).toHaveCount(0, {
    timeout: 30_000,
  });
});

test("an editor's changes are taken back by account, the dry run first", async ({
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
  const first = await editNote(editor, YOUNGEST, 'Tévedésből írt sor.');
  await editNote(editor, FATHER, 'Ez is tévedés.');

  // The history says it in words, narrowed to the editor.
  await page.goto('/admin/history');
  await expect(heading(page)).toHaveText(hu('admin.section.history'));
  await page.locator('#history-account').selectOption(editor.account.id);
  const entries = page.locator('[data-history] [data-entry]');
  await expect(entries).toHaveCount(2);
  await expect(entries.first()).toContainText('Fekete Ildikó');
  await expect(entries.first()).toContainText('Kovács János');
  await measured(page, 'admin-tree-05-history', testInfo);

  // Taking them back: whose, since which, what would happen.
  await page.locator('[data-link="revert"]').click();
  await expect(page).toHaveURL(`${ORIGIN}/admin/history/revert`);
  await page.locator('#revert-account').selectOption(editor.account.id);
  await page.locator(`[data-since="${first.seq}"]`).click();
  await action(page, 'dry-run').click();
  const plan = page.locator('[data-plan]');
  await expect(plan.locator('[data-reverted] [data-seq]')).toHaveCount(2);
  await expect(plan).toContainText(hu('admin.revert.plan.nothingYet'));
  // Nothing has changed yet.
  expect((await personOf(boss, YOUNGEST)).person.note).toBe('Tévedésből írt sor.');
  await measured(page, 'admin-tree-06-dry-run', testInfo);
  await action(page, 'revert').click();
  await expect(plan.locator('[data-confirm]')).toContainText(hu('admin.revert.confirm.snapshot'));
  await plan.locator('[data-confirm] [data-action="confirm"]').click();
  await expect(page.locator('[data-revert-done]')).toHaveText(hu('admin.revert.done', { n: 2 }));
  expect((await personOf(boss, YOUNGEST)).person.note).toBe(notes.youngest);
  expect((await personOf(boss, FATHER)).person.note).toBe(notes.father);

  // The audit log names it.
  await page.goto('/admin/history/audit');
  await expect(heading(page)).toHaveText(hu('admin.audit.title'));
  await expect(page.locator('[data-audit] [data-event="tree-revert"]').first()).toContainText(
    hu('admin.audit.event.tree-revert'),
  );
  await measured(page, 'admin-tree-07-audit', testInfo);
});

test('a removed photo is found in the trash, given back, removed again and deleted', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(180_000);
  const boss = await admin(site, page);
  const editor = await site.member(boss, { name: 'Fekete Ildikó', role: 'editor' });
  const device = await site.newDevice();
  await site.signIn(device.context(), editor);
  await device.goto('/about');
  // A picture drawn by the test, added to the youngest by the editor's page.
  const photo = await device.evaluate(async (person) => {
    const canvas = new OffscreenCanvas(320, 240);
    const g = canvas.getContext('2d')!;
    g.fillStyle = '#b03030';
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
  }, YOUNGEST);
  const remove = async () => {
    const { rev } = await personOf(editor, YOUNGEST);
    await editor.client.ok('POST', `/api/people/${YOUNGEST}/photos/remove`, { rev, photo });
  };
  await remove();

  await page.goto('/admin/trash');
  await expect(heading(page)).toHaveText(hu('admin.section.trash'));
  await expect(page.getByText(hu('admin.trash.rule'))).toBeVisible();
  const item = page.locator(`[data-photo="${photo}"]`);
  await expect(item).toContainText('Kovács Zalán');
  await expect(item).toContainText('Fekete Ildikó');
  await expect
    .poll(() =>
      item.locator('img').evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth),
    )
    .toBe(320);
  await measured(page, 'admin-tree-08-trash', testInfo);

  // Given back to Kovács Zalán.
  await item.locator('[data-action="restore"]').click();
  await expect(page.locator('[data-trash-said]')).toContainText('Kovács Zalán');
  expect((await personOf(boss, YOUNGEST)).person.photos.map((p) => p.id)).toContain(photo);
  await expect(page.locator('[data-trash="empty"]')).toBeVisible();

  // Removed again; once the editor has made another change, nothing can undo the removal.
  await remove();
  await editNote(editor, FATHER, 'Egy későbbi módosítás.');
  await page.reload();
  await item.locator('[data-action="purge"]').click();
  await expect(item.locator('[data-confirm]')).toContainText(hu('admin.trash.one.lines'));
  await item.locator('[data-confirm] [data-action="confirm"]').click();
  await expect(page.locator('[data-trash-said]')).toContainText(
    hu('admin.trash.purged', { photos: hu('admin.count.photos.one', { n: 1 }) }),
  );
  await expect(page.locator('[data-trash="empty"]')).toBeVisible();
  const trash = await boss.client.ok<{ photos: unknown[] }>('GET', '/api/admin/trash');
  expect(trash.photos).toEqual([]);
  expect((await personOf(boss, YOUNGEST)).person.photos).toEqual([]);
});

test('the storage and status pages show the numbers of the server', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(120_000);
  const boss = await admin(site, page);
  const storage = await boss.client.ok<{
    quota: number;
    folders: Record<string, unknown>;
    counts: { people: number; families: number; snapshots: number; accounts: number };
  }>('GET', '/api/admin/storage');

  await page.goto('/admin/storage');
  await expect(heading(page)).toHaveText(hu('admin.section.storage'));
  await expect(page.locator('[data-part="total"] [data-quota]')).toHaveAttribute(
    'data-quota',
    String(storage.quota),
  );
  await expect(page.locator('[data-folders] [data-folder]')).toHaveCount(
    Object.keys(storage.folders).length,
  );
  await expect(page.locator('[data-count="people"]')).toHaveText(
    hu('admin.storage.count.people', {
      people: storage.counts.people,
      families: storage.counts.families,
    }),
  );
  await expect(page.locator('[data-count="accounts"]')).toHaveText(
    hu('admin.storage.count.accounts', { n: storage.counts.accounts }),
  );
  await expect(page.getByText(hu('admin.storage.sweep.lead'))).toBeVisible();
  await action(page, 'sweep').click();
  await expect(page.getByText(hu('admin.storage.sweep.none'))).toBeVisible();
  await measured(page, 'admin-tree-09-storage', testInfo);

  const status = await boss.client.ok<{
    version: string;
    tree: { people: number; families: number };
    backup: unknown;
  }>('GET', '/api/admin/status');
  await page.goto('/admin/backup');
  await expect(heading(page)).toHaveText(hu('admin.section.backup'));
  await expect(page.locator('[data-fact="tree"]')).toHaveText(
    hu('admin.site.tree.ready', { people: status.tree.people, families: status.tree.families }),
  );
  if (status.version) {
    await expect(page.locator('[data-fact="version"]')).toHaveText(
      hu('admin.site.version', { version: status.version }),
    );
  }
  await expect(page.locator('[data-fact="uptime"]')).toBeVisible();
  if (status.backup === null || status.backup === undefined) {
    await expect(page.locator('[data-backup-lines]')).toHaveText(hu('admin.backup.none'));
  } else {
    await expect(page.locator('[data-backup-lines] li').first()).toBeVisible();
  }
  await expect(page.getByText(hu('admin.backup.how'))).toBeVisible();
  // There is no button that would pretend to start a backup.
  await expect(page.locator('.adm-page button', { hasText: /mentés/i })).toHaveCount(0);
  await measured(page, 'admin-tree-10-backup', testInfo);
});

test.describe('a tree file broken on purpose', () => {
  test.use({ tree: null });

  test('every administrator sees the banner and repairs it; a viewer is told it is read-only', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(180_000);
    const boss = await admin(site, page);
    const viewer = await site.member(boss, { name: 'Pintér Bori', role: 'viewer' });
    await closeWindow(boss);
    // A file written by hand: nobody has the permanent id the site needs.
    writeFileSync(
      join(site.dataDir, 'tree.ged'),
      '0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ilona /Kovács/\n1 SEX F\n' +
        '0 @I2@ INDI\n1 NAME Ferenc /Kovács/\n1 SEX M\n0 TRLR\n',
    );
    await site.restart();
    const me = await boss.client.ok<{ tree: { state: string } }>('GET', '/api/me');
    expect(me.tree.state).toBe('needs-admin');

    await page.goto('/');
    const banner = page.locator('[data-needs-admin="admin"]');
    await expect(banner).toContainText(hu('admin.banner.needsAdmin'));
    await banner.locator('[data-action="open-repair"]').click();
    await expect(page).toHaveURL(`${ORIGIN}/admin/repair`);
    await expect(heading(page)).toHaveText(hu('admin.repair.title'));
    await expect(page.locator('[data-load-problem="uids"]')).toHaveText(
      hu('admin.loadProblem.uids'),
    );
    await expect(page.getByText(hu('admin.repair.what.snapshot'))).toBeVisible();

    const other = await site.newDevice();
    await site.signIn(other.context(), viewer);
    await other.goto('/');
    await expect(other.locator('[data-needs-admin="member"]')).toHaveText(hu('tree.needsAdmin'));
    await expect(other.locator('[data-needs-admin="admin"]')).toHaveCount(0);

    await measured(page, 'admin-tree-11-repair', testInfo);
    await action(page, 'repair').click();
    await enterPassword(page);
    await expect(page.locator('[data-repaired="done"]')).toHaveText(hu('admin.repair.done'));
    await expect(page.locator('[data-repair="uid-added"]')).toHaveText(
      hu('admin.mend.uid-added', { n: 2 }),
    );
    await expect(page.locator('[data-needs-admin]')).toHaveCount(0);
    const fixed = await boss.client.ok<{
      alerts: string[];
      tree: { state: string; writable: boolean };
    }>('GET', '/api/admin/status');
    expect(fixed.tree.state).toBe('ready');
    expect(fixed.tree.writable).toBe(true);
    expect(fixed.alerts).not.toContain('needs-admin');
    await screenshot(page, testInfo, 'admin-tree-12-repaired');
  });
});
