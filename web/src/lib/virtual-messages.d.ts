// The two parts of the message catalogue, made at build time from
// internal/i18n/hu.json and en.json by the plug-in in vite.config.ts
// (which keys go where: lib/message-parts.ts).

declare module 'virtual:familytree-messages/main' {
  const part: Readonly<Record<'hu' | 'en', Readonly<Record<string, string>>>>;
  export default part;
}

declare module 'virtual:familytree-messages/admin' {
  const part: Readonly<Record<'hu' | 'en', Readonly<Record<string, string>>>>;
  export default part;
}
