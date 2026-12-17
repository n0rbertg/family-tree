// The sentences only the admin area shows (lib/message-parts.ts) travel in
// the admin area's chunk, not in the file every visit loads. Importing this
// module adds them to the catalogue, in both languages, before any module
// that imports it runs: AdminFrame.svelte imports it first, and so does every
// module of lib/admin that holds admin keys, so their tests have the texts
// too.
import admin from 'virtual:familytree-messages/admin';
import { addMessages } from '../i18n';

addMessages(admin);
