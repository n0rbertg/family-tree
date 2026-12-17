// The message catalogue (internal/i18n/hu.json and en.json, the one source of
// every sentence, shared with the Go server) reaches the browser in two
// parts, cut at build time by vite.config.ts:
//
//  - "main", in the JS file every visit loads;
//  - "admin", in the admin area's chunk (screens/admin/AdminFrame.svelte,
//    fetched only when an administrator opens /admin), added to the
//    catalogue by lib/admin/messages.ts before any admin page is drawn.
//
// A sentence belongs to the admin part when its key starts with "admin."
// and no screen outside the admin area shows it. The keys below are the
// exceptions: the family's own pages use them (the link to the admin area on
// "A családfáról", the banner of a tree that needs an administrator, the
// page title). src/lib/message-parts.test.ts follows the imports of the
// pages and fails when any file outside the admin chunk uses a key of the
// admin part; such a key is added here.
//
// Imported by vite.config.ts and by tests only, never by the page itself.

export type MessagePart = 'main' | 'admin';

/** Keys starting with this go with the admin area's chunk, except those below. */
export const ADMIN_PREFIX = 'admin.';

/** Keys with the admin prefix that pages outside the admin area use: they stay in the main file. */
export const ADMIN_KEYS_IN_MAIN: readonly string[] = [
  'admin.about.lead',
  'admin.about.open',
  'admin.banner.needsAdmin',
  'admin.repair.open',
  'admin.title',
];

/** Which part of the catalogue a key travels in. */
export function partOf(key: string): MessagePart {
  return key.startsWith(ADMIN_PREFIX) && !ADMIN_KEYS_IN_MAIN.includes(key) ? 'admin' : 'main';
}

/** One language's catalogue cut into its two parts; every key lands in exactly one. */
export function splitCatalogue(
  catalogue: Readonly<Record<string, string>>,
): Record<MessagePart, Record<string, string>> {
  const parts: Record<MessagePart, Record<string, string>> = { main: {}, admin: {} };
  for (const [key, text] of Object.entries(catalogue)) parts[partOf(key)][key] = text;
  return parts;
}
