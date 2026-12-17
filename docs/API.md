# The API

The contract between the Go server and the page. Everything here is enforced by `internal/httpd` and pinned by its
tests; the route table in `internal/httpd/api_routes.go` is the source, and `TestRouteTableIsTheContract` fails when
it and the test's copy of the list under "Routes" (`wantTable`) part ways.

Examples use invented people.

## Conventions

- **Base**: `/api/`. Only `GET` and `POST`. A `GET` has no body and changes nothing. A `POST` always carries **one
  JSON object**, `{}` when the route needs nothing — except `POST /api/media/upload`, whose body is the picture itself
  (see "Photos"), and `POST /api/admin/import`, whose body is the file itself (see "Import").
- **Every response of the application is JSON** (`Content-Type: application/json`, `Cache-Control: no-store`), except
  the bodiless `304` of `GET /api/tree`, a photo itself (`GET /api/media/…`: `200`, `206`, `304`; see "Photos";
  also `GET /api/admin/trash/{id}`) and a download (`GET /api/admin/export`, `GET /api/admin/snapshots/{name}`: `200`).
  Every error, also of the photo routes, is JSON. A path under `/api/` that is no route, or a route's path with another
  method, is `404 {"error":{"code":"not-found"}}`, never the page. So is every other spelling of such a path: another
  letter case, an escape, a doubled or trailing slash, a dot segment, also in front of `/api` (`//api/tree`,
  `/./api/tree`, `/x/../api/tree`). The API never answers with a redirect.
- **Every request that is not a `GET` or `HEAD` must send**
  - `X-FT-Request: 1` — else `403 request-header-missing`;
  - `Content-Type: application/json` (exactly; no `; charset=…`) — else `415 unsupported-media-type`. The upload
    takes `image/jpeg`, `image/png` or `image/webp` instead, exactly, and nothing else; the import
    `application/x-gedcom` or `application/zip`;
  - and must come from the application's own page: `Origin`, when the browser sends it, must be exactly `https://` +
    the site's host, and `Sec-Fetch-Site`, when sent, must be `same-origin` or `none` — else `403 cross-origin`.
    `fetch("/api/…", {method: "POST", headers: {"Content-Type": "application/json", "X-FT-Request": "1"}, body})`
    from the page satisfies all three.

  These are checked before the route is looked up. A `PUT`, `PATCH`, `DELETE` or `OPTIONS` therefore gets
  `403 request-header-missing` when it comes without the header (which is every cross-site preflight), and the
  `404 not-found` of "no such route" only when it carries the headers of a `POST`.
- **A `GET` under `/api/`** is refused the same way (`403 cross-origin`) when the browser says it comes from another
  site (`Sec-Fetch-Site` other than `same-origin` or `none`): only the application's own page reads the API.
- **Body**: at most 256 kB (`413 body-too-large`), valid UTF-8 (`400 invalid-utf8`), exactly one JSON object with no
  field the route does not know and every field of the right JSON type (`400 invalid-json`). Field names are spelt
  exactly as in this file (`"rev"`, not `"REV"` or `"Rev"`), and no name appears twice in one object; both are
  `400 invalid-json`. A field that is present with a value the route refuses is `400 invalid-input`, with `"field"`
  naming it where the server knows which.
- **Session**: the cookie `__Host-ft_session` (HttpOnly, Secure, SameSite=Lax, Path=/), set by `POST /api/join`. The
  page never reads or writes it. The server re-sends it from time to time (sliding 180 days, at most 400 days from
  the sign-in, and with a new value after a role change); nothing to do for the page. Without a valid session every
  route but the two anonymous ones answers `401 not-signed-in`: show the "ask for a new link" screen.
- **Ids**: people `I12`, families `F3` (the GEDCOM xrefs without `@`), accounts `a` + 10 hex digits, devices `d` + hex,
  invites `i` + hex. Ids are the only thing that travels in a URL: no name, no token, no search text, ever.
- **Times** are UTC, RFC 3339 (`"2026-12-13T09:00:00Z"`).
- **Errors**: `{"error":{"code":"kebab-case-code", …}}`. The server sends no prose; the page translates the code.
  Fields beside `code` are listed in the table at the end. A `429`, and the `403 wrong-password`, also carry the
  header `Retry-After` (seconds), the same number as the field `retryAfter`.

### Answers that do not come from the application

Between the page and the application stands the reverse proxy (nginx or Caddy as shipped in `deploy/`), and some
answers are its own. They are **not JSON** and carry no error code, so the page must tell them by their status alone
and must never try to read a code out of them:

| Answer | When | What the page does |
|---|---|---|
| `413`, not JSON | The request body is larger than the reverse proxy lets through (1 MB on every route of this file, 32 MB on `POST /api/media/upload` and `POST /api/admin/import`), whether or not its length was announced. The application's own limits (256 kB for JSON, `413 body-too-large`; 32 MiB for a photo, `413 photo-too-large`) are reached first by anything between the two. | "That did not work" (for a photo: `photo.error.tooLarge`); the page never sends such a body. |
| `429` with an HTML body | nginx's own limits (the shipped Caddy has none): on `POST /api/join` 30 presses a minute per address, 20 at once; on the upload and the import 4 bodies in flight per address and 8 in all. No `Retry-After`, no `retryAfter`. | The same message as for `429 rate-limited`: wait a little and try again. |
| `502`, `503`, `504` with an HTML page | The application is restarting or not answering (the reverse proxy's own bilingual page). | "The site cannot be reached, try again": the same as for no answer at all. |
| `403` `forbidden` or `421` `misdirected request` in plain text | The request did not come through the reverse proxy, or names a host that is not the site's. Never seen by the page in production. | As above. |

The rule for the page's fetch wrapper: an answer whose `Content-Type` is not `application/json`, or whose JSON is not
`{"error":{"code":…}}` on a status other than `2xx`, is "the site cannot be reached" (`429`: "too many attempts"),
whatever its status and whatever is in its body; and a `2xx` that is not JSON is not a success either
(`web/src/lib/api.ts`, pinned by `web/src/lib/api.test.ts`).

### Roles, the admin window, limits

| Word in this file | Meaning |
|---|---|
| anybody | No session needed. Exactly two routes: `GET /api/public` and `POST /api/join`. |
| viewer | Any signed-in account (viewer, editor or admin). |
| editor | Editor or admin. A viewer gets `403 forbidden`. |
| admin | Admin. Everybody else gets `403 forbidden`. |
| admin + window | Admin, and the admin password was entered on this device within the last 30 minutes ("step-up"). Without the window: `403 step-up-required` — show the password prompt, then repeat the request. This covers reading as well as changing: the list of accounts, an account's devices, the settings and the audit log are behind the window too. Only the notices and the state of the window itself, the site's status and the storage meter (counts, codes and times, no names) are read with the admin role alone. |
| edit limit | The route counts against the account's edit budget (60 at once, then one every 2 seconds). Over it: `429 rate-limited` with `retryAfter`. |
| upload limit | The route counts against the account's photo budget (30 at once, then one every 30 seconds). Over it: `429 rate-limited` with `retryAfter`. |
| join limit | 10 presses at once per address, then one every 10 seconds; `429 rate-limited`. |

Checks run in this order, and the first that fails answers: cross-origin / header (`403`), content type (`415`),
session (`401`), role (`403 forbidden`), admin window (`403 step-up-required`), rate limit (`429`), body (`413`,
`400`), the route's own rule about the thing addressed (`403 not-yours`, …), then the handler (`404`, `409`, …).

### The tree, revisions and undo

- `GET /api/tree` returns the whole tree as the view-model and its revision `rev`. The page keeps that copy and
  searches it locally. **There is no search route and no duplicates route**: "did you mean this Kovács János
  (1952)?" is answered by the page from the view-model it already holds, so that names never travel in a query.
- **Every change of the tree carries `"rev"`**: the revision of the copy the change was made on. If the tree has
  moved since, nothing is changed and the answer is `409 {"error":{"code":"stale-revision","rev":<current>}}`:
  fetch the tree again, show the user what changed, let them repeat. `rev` is required and never negative
  (`400 invalid-input`, `field: "rev"`).
- **Every successful change answers with the same object** (`Change` below): the new `rev`, the handle `seq` for
  undo, and `changed` — the people and families the change touched, in exactly the shape `GET /api/tree` has them —
  so the page can patch its copy without fetching the tree.
- **Undo** takes back the caller's own latest change by its `seq` (`POST /api/undo`). It carries no `rev`: the server
  checks that the records of that change are untouched since.
- **Sending a change again is safe with a `"request"` id.** The answer to a change can be lost after the server has
  made it (a dropped connection, a `502` from the reverse proxy). A change may carry `"request"`: an id of the page's own for
  that request (1–64 of `A–Z a–z 0–9 - _`; anything else `400 invalid-input`, `field: "request"`). If the same
  account has already made a change with that id, nothing is done again and the answer is that change's `Change`
  again: the same `seq`, `person`, `family` and the `rev` it made, with `changed: null` (fetch the tree), whatever
  the `rev` of the request says by now. So the page sends exactly the same body again (same `rev`, same `request`)
  after an answer that did not come, and takes a new id for a new change. The server knows a request by its id
  alone and does not compare the body, so an id must never be sent with other contents: the page keeps a form's
  fields as they were sent until that change has had an answer, and settles an open id before it sends anything
  newer. Ids are kept with the change in the
  journal (the latest 4,096 of the whole site; ids are per account), so they outlive a restart of the server, and are
  forgotten when the whole tree is replaced (import, restore, repair) and when the journal file that holds them is
  rotated away. The page keeps an open request in the browser beside the form's draft, so that it is sent again with
  the same id after a reload or the next sign-in too; because the server may have forgotten the id by then, the add
  form also asks before it adds a relative whose name a relative of the same relation already has. A change
  without `request` is not looked up; only its `rev` is checked.

```jsonc
// Change: the answer to every change of the tree
{
  "rev": 3,                 // the tree's revision now: the "rev" of your next change
  "seq": 2,                 // undo handle. 0: nothing was changed (every field already had the value sent); rev is then unchanged
  "person": "I2",           // the person created, linked, edited or deleted; absent when there is none
  "family": "F1",           // the family used, created or changed; absent when there is none
  "changed": {              // null if somebody else changed the tree in the same instant: fetch /api/tree then
    "persons":  [ /* view-model persons, complete, as they are now */ ],
    "families": [ /* view-model families, complete, as they are now */ ],
    "deletedPersons":  ["I9"],
    "deletedFamilies": ["F4"]
  },
  "undone": 6,              // only in the answer to an undo: the seq of the change taken back
  "linked": true            // only in the answer to "start with yourself"
}
```

To apply `changed`: replace or add each entry of `persons` and `families` by id, remove the ids in `deleted…`, set
the copy's `rev` to `rev`. People and families stay in the order of the tree only after a fresh `GET /api/tree`; new
ones may be appended.

### Dates and facts

```jsonc
// Date
{}                                         // not known
{"qualifier":"exact","y":1968,"m":6,"d":22}  // m and d are optional (a year, or a year and a month)
{"qualifier":"about","y":1970}             // qualifier: "exact" (also when absent on input), "about", "before", "after"
{"text":"BET 1900 AND 1905"}               // a date another program wrote in a form the application does not edit:
                                           // show it as it is; send it back unchanged to keep it, or replace it
```

Impossible dates (30 February, month 13, year below 1) and a death before the birth are `400 invalid-input`.

```jsonc
// Facts: a person's own data, in "facts" (edit) and "new" (a new relative). Every field is optional.
{
  "given": "Zoltán",              // at most 60 characters
  "surname": "Kovács",            // at most 60; a person needs a given name or a surname
  "marriedName": "Kovácsné Hegedűs Erzsébet",  // free text, at most 120; "" removes it
  "sex": "M",                     // "M", "F" or "U"
  "birth": { /* Date */ },        // {} removes the date
  "death": { /* Date */ },
  "deceased": true,               // true without a death date: "deceased, date unknown"; false: living (removes the death)
  "birthPlace": "Budapest",       // at most 120; "" removes it
  "deathPlace": "",
  "note": "Több sor is lehet.\nÍgy."  // at most 32 768 characters; "" removes it
}
```

A refused field is named: `400 {"error":{"code":"invalid-input","field":"death"}}` (`name` for given name and surname
together: both empty, or more than one GEDCOM line holds), so that the form can say so beside that field.

In an edit, a field that is absent (or `null`) stays as it is. Leading and trailing blanks, control characters and
invisible direction marks are removed by the server; a text that is too long is refused (`400 invalid-input`), not
cut. A new father is `M` and a new mother `F` unless `sex` says otherwise.

## Routes

| Method and path | Who | Notes |
|---|---|---|
| `GET /api/public` | anybody | |
| `POST /api/join` | anybody | join limit |
| `GET /api/me` | viewer | |
| `POST /api/me` | viewer | own language and text size |
| `POST /api/signout` | viewer | |
| `GET /api/tree` | viewer | ETag |
| `GET /api/people/{id}` | viewer | |
| `POST /api/people/{id}` | editor | edit limit; `rev` |
| `POST /api/people/{id}/relatives` | editor | edit limit; `rev` |
| `POST /api/people/{id}/delete` | editor | edit limit; `rev`; rule **own-person** |
| `POST /api/families/{id}` | editor | edit limit; `rev` |
| `POST /api/families/{id}/remove` | editor | edit limit; `rev` |
| `POST /api/undo` | editor | edit limit; rule **own-change** |
| `POST /api/tree/start` | admin + window | edit limit |
| `POST /api/media/upload` | editor | upload limit; body is the picture; `?person=` attaches it |
| `GET /api/media/{id}` | viewer | the photo, `image/jpeg` |
| `GET /api/media/{id}/thumb` | viewer | 320 px on the longer side |
| `GET /api/media/{id}/avatar` | viewer | 320 × 320 square |
| `GET /api/people/{id}/photos` | viewer | |
| `POST /api/people/{id}/photos` | editor | edit limit; `rev`; attach a stored photo |
| `POST /api/people/{id}/photos/main` | editor | edit limit; `rev` |
| `POST /api/people/{id}/photos/remove` | editor | edit limit; `rev` |
| `POST /api/people/{id}/photos/order` | editor | edit limit; `rev` |
| `GET /api/admin/stepup` | admin | |
| `POST /api/admin/stepup` | admin | enter the admin password |
| `POST /api/admin/stepup/password` | admin | set or change the admin password |
| `POST /api/admin/stepup/end` | admin | lock |
| `GET /api/admin/accounts` | admin + window | |
| `POST /api/admin/accounts` | admin + window | returns an invite link |
| `GET /api/admin/accounts/{id}` | admin + window | with the account's devices |
| `POST /api/admin/accounts/{id}` | admin + window | name, language, text size, linked person |
| `POST /api/admin/accounts/{id}/role` | admin + window | making an administrator signs the account out and returns an invite link |
| `POST /api/admin/accounts/{id}/disable` | admin + window | |
| `POST /api/admin/accounts/{id}/enable` | admin + window | |
| `POST /api/admin/accounts/{id}/invite` | admin + window | returns an invite link |
| `POST /api/admin/accounts/{id}/invite/end` | admin + window | |
| `POST /api/admin/accounts/{id}/devices/{device}/signout` | admin + window | ends that device's invite too |
| `POST /api/admin/accounts/{id}/password/clear` | admin + window | another administrator's forgotten password; signs the account out and returns an invite link |
| `GET /api/admin/notices` | admin | readable without the window: the warnings must reach every device of an administrator |
| `POST /api/admin/notices/read` | admin + window | |
| `GET /api/admin/settings` | admin + window | |
| `POST /api/admin/settings` | admin + window | |
| `GET /api/admin/audit` | admin + window | |
| `POST /api/admin/import` | admin + window | body is the file; analyses, changes nothing |
| `POST /api/admin/import/confirm` | admin + window | edit limit; carry out or cancel by token |
| `GET /api/admin/export` | admin + window | `?format=ged` or `zip`; a download |
| `GET /api/admin/history` | admin + window | |
| `POST /api/admin/history/revert` | admin + window | edit limit; dry run first |
| `GET /api/admin/snapshots` | admin + window | |
| `POST /api/admin/snapshots` | admin + window | edit limit; take one now |
| `POST /api/admin/snapshots/restore` | admin + window | edit limit; also "undo import" |
| `GET /api/admin/snapshots/{name}` | admin + window | a download |
| `POST /api/admin/repair` | admin + window | edit limit |
| `GET /api/admin/trash` | admin + window | |
| `GET /api/admin/trash/{id}` | admin + window | the photo, `image/jpeg` |
| `POST /api/admin/trash/restore` | admin + window | edit limit; `rev` |
| `POST /api/admin/trash/purge` | admin + window | edit limit |
| `POST /api/admin/media/sweep` | admin + window | edit limit; moves every unattached photo to the trash |
| `GET /api/admin/status` | admin | readable without the window, for the banner |
| `GET /api/admin/storage` | admin | readable without the window |
| `GET /api/about` | viewer | version and two counts |

This table is the "who may do what" matrix of the server; `TestAuthMatrix` walks every line as: no proxy secret,
anonymous, viewer, editor, admin, admin + window.

---

## Before signing in

### `GET /api/public`

All the application says to somebody who is not signed in. No names, no counts.

```json
{"initialised": false, "lang": "hu", "langs": ["hu", "en"]}
```

- `initialised`: at least one account exists. `false`: the site is not set up yet.
- When the server could not read its account data at start, this route answers `503 unavailable` instead: that is
  not a site without accounts, and the page must not offer "not set up yet" for it (show "the site cannot be
  reached"). `/healthz` is `503` in that state as well.
- `lang`: the language the browser asks for (`Accept-Language`) if it is one of `langs`, else `"hu"`. The page lets
  `?lang=` in its own address win.

### `POST /api/join`

The press of the join button. The page reads the token from the fragment of the invite link
(`https://<site>/join#<token>`), removes the fragment from the address bar, and sends the token **in the body**.

```json
{"token": "Example_Token-0123456789abcdefghijklmnopqrs"}
```

Every outcome is a `200`; `outcome` says which:

| `outcome` | Meaning | Other fields |
|---|---|---|
| `ok` | Signed in. The session cookie is set (or, on a device that already was signed in, kept: an old link opened again on such a device just opens the tree and uses nothing up). On a signed-in device a working invite signs the device in afresh in two cases only, each with a new session cookie and a new device id in `me.device.id`: the invite is another account's (the device changes over to it), or it is the newest invite of the device's own account, an administrator without an admin password, and the device came in with an earlier one (the device may then set the password: `me.stepUp.canSetPassword`). The page tells "nothing changed" from these by comparing `me.device.id`. | `me`: what `GET /api/me` answers |
| `expired` | The invite was real but works no longer because it ran out or was superseded: an administrator's 30 days unused, used up, or 24 hours after its first use; an editor's or viewer's (a family link) 180 days after it was made; or replaced by a newer invite, or ended when the account became an administrator or stopped being one. Greet the person by name and tell them whom to ask for a new link. | `name`; `contact` if the administrators set one |
| `device-limit` | The account already has 5 devices in use and none of them gives way (see "How long an invite works" under Accounts). Same screen as `expired`, other wording; the administrators are told. | `name`; `contact` if set |
| `disabled` | The account is disabled. | — |
| `unknown` | No such invite (mistyped, cut off by the messaging app, or never issued), **or one that was ended on purpose**: by an administrator, together with a device that was signed out, or with the account being disabled. Whoever holds a link that was taken away learns nothing from it, not even whose it was; the administrators see the attempt in the audit log. | — |

```json
{"outcome": "ok", "me": {"account": {"id": "a829fb78160", "name": "Kovács Géza", "role": "admin", "lang": "hu", "textSize": "normal"},
  "person": null, "device": {"id": "d345405b6c2c5", "label": "Chrome · Windows", "created": "2026-12-13T09:00:00Z", "lastSeen": "2026-12-13T09:00:00Z"},
  "stepUp": {"active": false, "hasPassword": false, "canSetPassword": true}, "tree": {"state": "empty", "rev": 1}, "unreadNotices": 1}}
```

```json
{"outcome": "expired", "name": "Nagy Réka", "contact": {"name": "Kovács Géza", "phone": "+36 30 123 4567"}}
```

Errors: `429 rate-limited` (join limit, per address); the body errors.

---

## The session

### `GET /api/me`

```jsonc
{
  "account": {"id": "a829fb78160", "name": "Kovács Géza", "role": "admin",   // "viewer" | "editor" | "admin"
              "lang": "hu",            // "hu" | "en"
              "textSize": "normal"},   // "normal" | "large"
  "person": "I1",                      // the person in the tree this account is; null if not linked (or the person is gone)
  "device": {"id": "d345405b6c2c5", "label": "Chrome · Windows", "created": "…", "lastSeen": "…"},
  "stepUp": {
    "active": true,                    // the admin window is open on this device
    "until": "2026-12-13T09:30:00Z",   // absent when not active
    "remaining": 1800,                 // seconds left by the server's clock; absent when not active
    "hasPassword": true,               // false: an administrator must set a password first
    "canSetPassword": true             // only for an administrator without a password, on a device that may set the
                                       // first one (see "The admin password"); absent everywhere else
  },
  "tree": {"state": "ready",           // "ready" | "empty" | "needs-admin"
           "rev": 2},
  "unreadNotices": 2                   // administrators only; absent for everybody else
}
```

- `tree.state` `empty`: nobody is in the tree; an administrator is offered "start with yourself" (or the import of a
  file in the admin area). `needs-admin`: the tree file failed validation or cannot be read; reading works with what could be read,
  every change answers `503 needs-admin`. Show the tree read-only with a notice.
- `stepUp` is always present; for a viewer or editor it is `{"active": false, "hasPassword": false}`.
- A first administrator right after joining has `role: "admin"`, `stepUp.hasPassword: false` and
  `stepUp.canSetPassword: true`: send them to "set the admin password" (`POST /api/admin/stepup/password` with only
  `new`). An administrator with `hasPassword: false` and no `canSetPassword` cannot set it from this device: tell
  them to ask for a new invitation (see "The admin password"). Until then they use the site as an editor.
- An account that is disabled is signed out everywhere: its devices get `401 not-signed-in` like any device whose
  session has ended, and the page shows the same "ask for a new link" screen. The API does not tell a disabled
  account's old device that the account is disabled; only a press of the join button does (`outcome: "disabled"`).

### `POST /api/me`

Change one's own language and text size; either field may be left out. Answers like `GET /api/me`.

```json
{"lang": "en", "textSize": "large"}
```

Errors: `400 invalid-input` with `field` `lang` or `textSize`. Nothing else about one's own account can be changed
here (a `name` or `role` field is `400 invalid-json`).

### `POST /api/signout`

Body `{}`. Signs this device out and clears the cookie. `{"ok": true}`.

---

## Reading the tree

### `GET /api/tree`

The view-model: exactly the shape of `testdata/fixtures/*.viewmodel.json` (see `testdata/fixtures/README.md`).

```jsonc
{
  "rev": 3,
  "persons": [
    {"id": "I1", "uid": "c3a65982-d9ea-4f31-96f9-071782840bdd",
     "names": [{"type": "birth", "given": "Géza", "surname": "Kovács"}],   // names[1], if any: {"type":"married","full":"…"}
     "sex": "M",                       // "M" | "F" | "U"
     "birthYear": 1975, "deathYear": null,
     "deceased": false,                // has a death, or was born more than 110 years ago
     "photo": null,                    // id of the main photo
     "hasNote": true,                  // has a note with more than white space (text: GET /api/people/{id}); left out when false
     "famc": [],                       // families the person is a child of; famc[0] is the one displayed
     "fams": ["F1"]},                  // families the person is a partner in
    …
  ],
  "families": [
    {"id": "F1", "partners": ["I1", null],   // always two slots; null = empty
     "children": ["I2"], "marrYear": null}
  ]
}
```

An empty tree is `{"rev": N, "persons": [], "families": []}`.

**ETag.** The response carries `ETag`. Because nothing is cached (`no-store`), the page keeps the ETag next to its
copy and sends it itself: `If-None-Match: "<etag>"`. While the tree is unchanged the answer is `304` with no body;
otherwise `200` with the tree and a new ETag. The ETag is opaque (it also changes when the server restarts and at New
Year); do not derive anything from it. Compression is the reverse proxy's business.

### `GET /api/people/{id}`

Everything about one person, for the side panel and the edit form.

```jsonc
{
  "rev": 5,                               // the revision this was read at: the "rev" of a change made from this panel
  "person": {
    "id": "I2", "uid": "a175eea4-7722-4b88-b98a-c147b7c61abc",
    "given": "Zsófia", "surname": "Kovács", "marriedName": "Kovács Zsófia",
    "sex": "F",
    "birth": {"qualifier": "exact", "y": 2004}, "birthPlace": "",
    "death": {"qualifier": "about", "y": 2020}, "deathPlace": "",
    "deceased": true,                     // there is a death (with or without a date)
    "note": "Első sor.\nMásodik sor.",
    "photos": [{"id": "6458…0d53", "main": true}],   // in their order, the main one first; [] for none (see "Photos")
    "famc": ["F1"], "fams": []
  },
  "relatives": {                          // ids only: names and years come from the view-model the page holds
    "parents":  [{"id": "I1", "family": "F1"}],          // of every family in famc, the displayed one first
    "siblings": [{"id": "I7", "family": "F1"},           // full siblings, then
                 {"id": "I9", "family": "F4", "half": true}],  // children of a parent's other families
    "spouses":  [{"id": "I3", "family": "F2"}],
    "children": [{"id": "I5", "family": "F2"}]
  },
  "families": [                           // the families the person is a partner in, for "add child" and the marriage
    {"id": "F2", "partner": "I3",         // null: a single parent
     "children": ["I5"], "married": true, "marriage": {"qualifier": "exact", "y": 2001, "m": 6}}
  ],
  "lastChange": {                         // null if nobody changed this person since the tree was imported or restored
    "seq": 4, "time": "2026-12-13T09:00:00Z",
    "account": "a9c0a3c0430", "name": "Nagy Réka",       // name "" if the account is gone; "cli" is the command line
    "mine": true,                         // the caller made it
    "kind": "change",                     // "change" | "start" | "undo" | "revert"
    "op": "edit-person",                  // edit-person, add-parent, add-spouse, add-child, add-sibling, remove-relationship, set-marriage, add-photo, set-main-photo, remove-photo, order-photos, …
    "canUndo": true,                      // the caller may undo it now: POST /api/undo {"seq": 4}
    "subject": {                          // only with canUndo: what the change was about, for the question
                                          // the page asks before the undo; absent when it names nobody (a photo)
      "person": "I15",                    // the person the change added, linked, edited, unlinked or deleted
      "created": true,                    // it added "person": undoing it takes them off the tree (else absent)
      "given": "Zsófia", "surname": "Kovács",   // delete-person only: the name of the person deleted
      "family": {"id": "F12", "partners": ["I28", "I34"], "children": ["I35", "I37"]}
                                          // remove-relationship, set-marriage: that family's members before
    }
  },
  "canDelete": true                       // the caller may delete this person (see the delete route)
}
```

`canUndo` and `canDelete` are hints for showing buttons; the routes decide. `canDelete` is `true` for an
administrator also while the admin window is closed (the delete then answers `step-up-required`).

Errors: `404 not-found` (no such person).

---

## Changing the tree

All of these: editor, edit limit, body with `rev` (except undo and start), answer `Change`. The five below up to
and including delete also take the optional `"request"` id (see "The tree, revisions and undo"). Common errors:
`409 stale-revision` (`rev`), `503 needs-admin` (the tree is read-only), `507 storage-full`, `429 rate-limited`,
`404 not-found` (a person or family named in the path or the body does not exist), `400 invalid-input`.

### `POST /api/people/{id}` — edit a person's facts

```json
{"rev": 4, "facts": {"marriedName": "Kovács Zsófia", "death": {"qualifier": "about", "y": 2020}, "note": "Első sor.\nMásodik sor."}}
```

Answer: `Change` with `person` = the id and the person in `changed.persons`. If nothing differs from what is stored,
`seq` is `0`, `rev` unchanged and `changed` empty.

### `POST /api/people/{id}/relatives` — every row of the relationship table

`{id}` is the person the relative is added to.

```jsonc
{
  "rev": 2,
  "relation": "child",          // "father" | "mother" | "spouse" | "child" | "sibling"
  "new": { /* Facts */ },       // a new person …
  "existing": "I7",             // … or somebody who is in the tree. Exactly one of the two.
  "family": "F1",               // optional, see below
  "otherParent": "I3",          // child only
  "otherParentUnknown": false   // child only
}
```

| `relation` | What happens | Choices |
|---|---|---|
| `father`, `mother` | The person gets a parent. If they have a parent family, the parent takes its free place (and so becomes the parent of the siblings in it too); if both places are taken: `409 family-full`. Without a parent family one is created. | `family`: which of the person's parent families (default: the displayed one, `famc[0]`). |
| `spouse` | A new family for the couple. | **"Also the parent of X and Y?"** — if the person is a single parent in a family (`families[i].partner == null` with children) and the user says yes, send `family` = that family: the spouse takes its free place. Without `family`: a family of their own, the children stay with the one parent. |
| `child` | With no family of the person: a single-parent family is created. With one: the child goes there (show "other parent: Mária (change)"). With two or more and no choice: `409 choose-family` with `families` — ask **"who is the other parent?"** and send again with one of the choices. | `family`: this family · `otherParent`: this person (their family together is used, or created) · `otherParentUnknown: true`: a family of the person alone. |
| `sibling` | The sibling joins the person's displayed parent family. If the person has none but the existing sibling has, the person joins that one. If neither has: a family without parents with both as children. | None (`family` is refused). Two existing people who both have parents: `409 both-have-parents`. |

Answer: `Change` with `person` = the new or linked person, `family` = the family used or created, and in `changed`
every person and family whose view-model entry changed (the new person, the person in the path, the family).

Errors beside the common ones: `409 cycle` (the link would make somebody their own ancestor, or it is the same
person), `409 already-linked` (they are already related this way), `409 not-linked` (`family` is not a family of the
person), `409 family-full`, `409 choose-family` (`families`), `409 both-have-parents`; `400 invalid-input` with
`field` `relation`, `new` (not exactly one of `new`/`existing`), `otherParent` (on a relation other than child) or
`family` (on a sibling).

### `POST /api/families/{id}/remove` — remove a relationship

Nobody is deleted: `person` leaves the family `{id}`, as a partner ("is not the spouse, not the parent of these
children") or as a child ("is not a child of these parents").

```json
{"rev": 6, "person": "I2"}
```

A family that relates nobody to anybody afterwards is deleted (it is then in `changed.deletedFamilies`). Errors:
`409 not-linked` (the person is not in that family).

### `POST /api/families/{id}` — the marriage of a family

```json
{"rev": 5, "married": true, "date": {"y": 2001, "m": 6}}
```

`married: true` without `date`: married, date unknown. `married: false` removes the marriage (a `date` with it is
`400`). Answer: `Change` with the family in `changed.families`.

### `POST /api/people/{id}/delete` — delete a person

```json
{"rev": 8}
```

Rule **own-person**: an **editor** may delete only a person **they added themselves within the last 24 hours**
(`403 not-yours` otherwise, also for an id that does not exist); an **administrator** anybody, with the admin window
open (`403 step-up-required` without). The person leaves every family; families left without meaning are deleted;
`changed` lists `deletedPersons`, `deletedFamilies` and the relatives whose entries changed. The author's undo brings
the person back.

### `POST /api/undo` — take back one's own latest change

```json
{"seq": 4}
```

`seq` is the handle from the change's answer (or from `lastChange.seq`); `0` or absent means "my latest change". No
`rev`. Rule **own-change**: everybody — administrators too — undoes only **their own latest** change.

Answer: `Change`, with `undone` = the seq taken back and its own new `seq` (an undo cannot itself be undone).

| Error | Meaning |
|---|---|
| `403 not-yours` | `seq` is not the caller's latest change: somebody else's, an older one of theirs, or one already taken back. |
| `409 nothing-to-undo` | The caller has no change that can be taken back (none yet, the latest is itself an undo, or the whole tree was replaced since). |
| `409 undo-conflict` | Somebody changed the same person or family since. Nothing happens; the user edits by hand. |
| `409 cycle` | The old links no longer fit the tree. |
| `409 photo-gone` | The change took a photo away, and the photo has been deleted from the trash since (for example by hand on the server): taking it back would give the person a photo that cannot be shown. Nothing happens. |

For the page, `not-yours` and `nothing-to-undo` on an undo both mean "there is nothing to undo any more".

**Known limit: a change over 1 MiB cannot be undone.** The journal keeps each change as the records it changed, as
they were before and after, in one line of at most 1 MiB. A change that needs more (in practice an edit, a photo
change or the deletion of a person whose own record is over about half a megabyte: some 6,000 photos on one person,
or a very long imported note; or the deletion of a person with tens of thousands of photos) is saved all the same,
but is journalled without its records, after a forced snapshot of the tree as it was (`reason` `bulk`). It is not
offered for undo (`lastChange.canUndo` `false`; `POST /api/undo` answers `409 nothing-to-undo`), and a revert by
account does not take it back either (it is neither in `reverted` nor in `skipped`). An administrator takes it back by restoring that snapshot (`snapshot` in its history entry),
which also takes back every change made after it. The family's own trees are far below this.

### `POST /api/tree/start` — "start with yourself"

Admin + window, and only while `tree.state` is `empty`. Creates the first person from `facts` and links them to the
caller's account.

```json
{"facts": {"given": "Géza", "surname": "Kovács", "sex": "M", "birth": {"y": 1975, "m": 4, "d": 2}, "birthPlace": "Debrecen"}}
```

Answer: `Change` with `person` and `linked` (`false` only if the person was created but the account could not be
linked, on a full disk: the link can then be set on the account's page). Errors: `409 tree-not-empty`,
`400 invalid-input`, `503 needs-admin`.

---

## Photos

Photos are stored once, as a cleaned JPEG (at most 2560 px a side, no metadata: no place, no camera, no date), and
named by the SHA-256 of that JPEG: 64 lower-case hexadecimal digits. The same picture uploaded twice is the same photo.
A person has several photos in an order; the first is the main one, which the view-model calls `photo` and which the
tree shows. One photo can belong to several people (a wedding picture). The file of a photo leaves the store (for the
trash, where an undo finds it) only when no person has it any more.

### `POST /api/media/upload` — send a photo

Editor; upload limit. **The body is the picture itself**, not JSON and not a form: the bytes of the file, at most
32 MiB, with `Content-Type` exactly `image/jpeg`, `image/png` or `image/webp`, and the same `X-FT-Request: 1`, `Origin`
and `Sec-Fetch-Site` as every other request that changes something (else `403`/`415` as there; nothing is read).

```js
fetch("/api/media/upload?person=I12&rotate=90", {method: "POST", body: file /* or a Blob */,
  headers: {"Content-Type": "image/jpeg", "X-FT-Request": "1"}})
```

The type is a label for the cross-origin checks; what the file is, the server decides from its bytes (a PNG sent as
`image/jpeg` is taken as the PNG it is). A file the browser calls something else (`image/heic`, `image/gif`) cannot
be sent with its own type (`415 unsupported-media-type`); the page can say why from the file's type with the
`photo.error.<kind>` message, and a file sent anyway under one of the three types gets `photo-format` with its
`kind`.

Query parameters, each at most once and nothing else (a file name never travels; any other parameter is
`400 invalid-input`):

| Parameter | |
|---|---|
| `rotate` | `0` (default), `90`, `180` or `270`: the user's quarter turn clockwise, on top of what the camera's own orientation mark says (which is always applied). Else `400 invalid-input`, `field: "rotate"`. |
| `person` | Optional. The person the photo is for: it is attached in the same request, as one change of the tree (journalled, undoable by the uploader like any change, `lastChange.op` `add-photo`). The first photo of a person becomes the main one; a later one goes to the end. A person who does not exist is `404 not-found` before anything is read. |

The upload carries **no `rev`**: adding a photo reads and overwrites nothing the user was looking at, and an upload
takes long enough for somebody else's edit to come in between.

Answer:

```jsonc
{
  "photo": {"id": "3f9a…c210", "width": 2560, "height": 1920,
            "existed": false},          // true: the same photo was stored already; nothing new was stored
  "change": { /* Change */ }            // only with ?person=: the attachment. seq 0 (and rev unchanged) when the
                                        // person had this photo already, e.g. a retry whose first answer was lost
}
```

**One at a time.** The page sends one photo after the other. A second upload of the same account while one is in
progress is `429 photo-busy` (`retryAfter`) at once; so is a full queue of the server (`503 photo-busy`, `retryAfter`;
a few photos are processed one after the other, the rest are turned away unread). Wait and send again.

**Stored but not attached.** When the photo was stored but could not be attached to the person (the person was deleted
meanwhile, the tree is read-only, the disk filled up in between), the error carries the photo's id:
`{"error":{"code":"needs-admin","photo":"3f9a…c210"}}`. The page keeps the id and attaches it later with
`POST /api/people/{id}/photos`; the picture need not be sent again. A stored photo that nobody has is moved to the
trash after a day. Who is uploading is asked again just before the photo is attached: if the device was signed out
or the account disabled while the picture was on its way, the answer is `401 not-signed-in`, if the account was made
a viewer `403 forbidden`, each with the photo's id, and the tree is not changed.

Errors of the picture — each says what the page tells the user (`internal/i18n`, keys `photo.error.*`):

| Status | Code | Extra fields | Meaning | Message |
|---|---|---|---|---|
| 400 | `photo-empty` | | Nothing was sent. | `photo.error.empty` |
| 413 | `photo-too-large` | `max` (bytes) | More than 32 MiB. (A body larger than the reverse proxy allows on this route, 32 MB, is the proxy's own `413`, not JSON.) | `photo.error.tooLarge` |
| 415 | `photo-format` | `kind` | Not a JPEG, PNG or WebP. `kind`: `heif` (iPhone HEIC), `avif`, `gif`, `tiff` (also camera raw files), `bmp`, `svg` (also other XML), `pdf`, `unknown`. | `photo.error.<kind>` |
| 415 | `photo-unsupported` | `kind` | A JPEG, PNG or WebP of a kind the server does not read: an animated WebP, a 12-bit, lossless or arithmetic-coded JPEG. | `photo.error.unsupported` |
| 422 | `photo-too-many-pixels` | `width`, `height` (when known) | Decoding it would take more memory than allowed (about 200 MB: some 100 million pixels for an ordinary JPEG, fewer for a progressive one, a 16-bit PNG or a lossless WebP), or a side is over 65,535 px. Refused before it is decoded. | `photo.error.tooManyPixels` |
| 422 | `photo-damaged` | `kind` (when known) | It says it is a JPEG, PNG or WebP but cannot be read as one (cut off, corrupt, a picture header with something else behind it). | `photo.error.damaged` |
| 422 | `photo-timeout`, `photo-out-of-memory` | | Processing took too long or too much memory and was stopped. | `photo.error.timeout` |
| 409 | `photo-unattached` | `max` | The account has `max` (20) photos, or 50 MB of them, uploaded in the last day that nobody has been given. Refused before the photo is read. Attach them (`POST /api/people/{id}/photos`), or wait. | `photo.error.unattached` |
| 429 | `photo-busy` | `retryAfter` | Another upload of this account is in progress. | `photo.error.busy` |
| 503 | `photo-busy` | `retryAfter` | The server is processing other photos. | `photo.error.busy` |
| 500 | `photo-failed` | | Processing failed for another reason (a bug; details in the server log). | `photo.error.failed` |
| 400 | `body-incomplete` | | The upload broke off. | `error.network` |

and `400 invalid-input` (`rotate`, `person`, an unknown parameter), `404 not-found` (`person`), `507 storage-full`,
`429 rate-limited` (the upload limit), `403 forbidden` (a viewer), and with `person` every error of a change of the
tree (`503 needs-admin`, …), then with `photo`. Nothing is stored for any error that has no `photo`.

### `GET /api/media/{id}`, `GET /api/media/{id}/thumb`, `GET /api/media/{id}/avatar`

Viewer. The photo (`{id}`), a copy at most 320 px on the longer side (`/thumb`, for lists and cards), or a 320 × 320
square cut from it (`/avatar`, centred, placed high on portraits; for the round pictures). For `<img src>`: the browser
sends the session cookie itself.

```http
HTTP/1.1 200 OK
Content-Type: image/jpeg
Content-Length: 412377
Cache-Control: private, max-age=31536000, immutable
ETag: "3f9a…c210"                 (thumb: "3f9a…c210-thumb", avatar: "3f9a…c210-avatar")
Content-Disposition: inline; filename="photo.jpg"
Accept-Ranges: bytes
Last-Modified: …
X-Content-Type-Options: nosniff
```

- The answer never changes for an id (the id is the hash of the content), so the browser keeps it for a year and
  does not ask again. `If-None-Match` with the ETag gives `304`; `Range` gives `206` (`If-Range` is honoured);
  `HEAD` works. `416 range-not-satisfiable` and `412 precondition-failed` are JSON like every error.
- `404 not-found` for an id that is not a stored photo: one that never existed, is not of the form, or lies in the
  trash (a removed photo is not shown, and the answer does not say whether it ever existed). An undo that gives the
  photo back to somebody makes it visible again.
- Never without a session: `401 not-signed-in` (photos are never public), `403 cross-origin` from another site's page.

### `GET /api/people/{id}/photos`

Viewer. `{"rev": 7, "photos": [{"id": "3f9a…c210", "main": true}, {"id": "77b0…19ae", "main": false}]}`: the person's
photos in their order, the main one first; the same list as `person.photos` in `GET /api/people/{id}`. `404 not-found`.

### Changing a person's photos

Editor, edit limit, body with `rev`, answer `Change` (with the person in `changed.persons`, whose `photo` is the main
photo now). Common errors as for every change of the tree; `400 invalid-input` with `field: "photo"` for a `photo`
that is not of the form of an id.

**`POST /api/people/{id}/photos`** `{"rev": 7, "photo": "3f9a…c210"}` — give the person a stored photo: one whose
attachment failed after its upload, or one another person has already (the same file, shared). It goes to the end
(the main one, if it is the person's first). `404 not-found` with `field: "photo"` when no such photo is stored (also
when it is in the trash); `409 already-linked` when the person has it.

**`POST /api/people/{id}/photos/main`** `{"rev": 7, "photo": "77b0…19ae"}` — make it the main photo: it moves to the
front. `409 not-linked` if the person does not have it. Sending the main photo again changes nothing (`seq` 0).

**`POST /api/people/{id}/photos/remove`** `{"rev": 7, "photo": "3f9a…c210"}` — the photo is no longer the person's.
If it was the main one, the next becomes main. The file stays as long as somebody else has the photo; otherwise it
goes to the trash (and its address answers `404`), from where the remover's undo brings it back. `409 not-linked`.

**`POST /api/people/{id}/photos/order`** `{"rev": 7, "photos": ["77b0…19ae", "3f9a…c210"]}` — the person's photos in a
new order, each exactly once; the first becomes the main one. `400 invalid-input` with `field: "photos"` when the list
is not exactly the person's photos.

---

## Administration

### The admin password

The admin window belongs to one device (one session) and lasts 30 minutes from the password being entered; it is not
extended by use.

**`GET /api/admin/stepup`** → the `stepUp` object of `GET /api/me`:
`{"active": true, "until": "2026-12-13T09:30:00Z", "remaining": 1800, "hasPassword": true}`.

**`POST /api/admin/stepup`** `{"password": "…"}` → the same object, now active.

| Error | Meaning |
|---|---|
| `403 wrong-password` | With `retryAfter` (and `Retry-After`): seconds until the next attempt **from this device** is looked at. The wait doubles with every wrong attempt in a row on the device: 1 s, 2 s, 4 s … up to 15 minutes. |
| `429 too-many-attempts` | An attempt during that wait; the password was not looked at. `retryAfter`. |
| `409 no-password` | The account has no admin password yet: set one. |

The wait belongs to the device the wrong password was entered on. Another device of the same account that has not
failed is not made to wait, so somebody guessing on one device (a forwarded link, a copied cookie) cannot keep the
administrator out of the window on theirs. From 50 wrong attempts in a row on all devices of the account together,
every device that has itself failed waits the full 15 minutes after each further failure. A device's count starts
again after a right password on it, and after 24 hours without a failure. After the third wrong attempt in a row on a
device the administrators get a notice (`wrong-password`), which names the device so that it can be signed out.

**`POST /api/admin/stepup/password`** `{"current": "…", "new": "…"}` → the `stepUp` object, active.

- An account **without** a password sets its first one with `new` alone, **from a device that has just signed in
  for the purpose**: one that signed in with the invite issued while the account was an administrator without a
  password, within 24 hours of that invite's first use (`stepUp.canSetPassword` is `true` exactly there). This is
  what the first administrator does right after joining, and what an account does after it was made an
  administrator or its password was removed: both sign the account out everywhere and issue a fresh invite. Every
  other device of the account gets `403 fresh-link-required`, however long it has been signed in: a device that was
  signed in to the account before it became an administrator, or one that comes back months after nobody set a
  password, does not get to claim the admin rights. The way on is a new invite from another administrator
  (`POST /api/admin/accounts/{id}/invite`) or from the command line (`familytree admin invite --account …`),
  opened on any device: on one that is still signed in to the account, pressing the join button
  (`POST /api/join`) signs it in afresh with that invite, and it then may set the password.
- An account **with** a password must send `current` (errors as for entering it).
- `new`: 15 to 256 characters (`400 password-too-short` with `min`, `400 password-too-long` with `max`), not
  trivially guessable (`400 password-weak`: one character repeated, a repeated pattern, common words, keyboard rows,
  the account's own name). Show the rule as "at least 15 characters — a sentence of four or five words works well".

**`POST /api/admin/stepup/end`** `{}` → `{"active": false, "hasPassword": true}`. The "lock" button.

### Accounts

```jsonc
// Account, as the administrators see it
{
  "id": "a9c0a3c0430", "name": "Nagy Réka", "role": "editor", "lang": "hu", "textSize": "large",
  "person": "I2",                 // linked person; null for none
  "personMissing": true,          // only when the account is linked to a person who is no longer in the tree
  "disabled": false,
  "created": "2026-12-13T09:00:00Z",
  "createdBy": "a829fb78160",     // an account id, or "cli" for the command line
  "state": "signed-in",           // "never-opened" | "signed-in" | "signed-out"
  "devices": 1,                   // devices signed in now
  "firstSignIn": "…", "lastSeen": "…",   // absent while never opened; lastSeen is accurate to about ten minutes
  "invite": {                     // the newest invite, without its secret; null for none
    "id": "i695725fbb3be", "account": "a9c0a3c0430",
    "state": "open",              // "unused" (waiting, see expires) | "open" (used, still signing devices in) | "spent" | "expired" | "ended"
    "created": "…", "createdBy": "a829fb78160",
    "expires": "2026-12-14T09:00:00Z",   // when it stops working by itself; absent once it does not work (see below)
    "firstUsed": "…",             // absent while unused
    "uses": 1,                    // sign-ins with it (at most 3 for an administrator's; a family link's count every opening)
    "ended": "…"                  // only for "ended"
  },
  "hasPassword": false            // an admin password is set
}
```

**How long an invite works goes by the account's role**, as it is when the invite is used or listed (nothing about
it is stored with the invite):

| Role | `state` while it works | `expires` | Then |
|---|---|---|---|
| `admin` | `unused` | 30 days after `created` | `expired` if never used by then |
| `admin` | `open` (at most 3 devices) | 24 hours after `firstUsed` | `spent` after 3 devices or 24 hours |
| `editor`, `viewer` ("family link") | `unused`, then `open` (any number of devices, one after another) | 180 days after `created`, in both states | `expired` at 180 days; never `spent` |

Either kind is `ended` when a newer invite is made for the account, an administrator ends it, the account is
disabled, a device that came in with it is signed out from the account's page (`.../signout`), or the account
becomes an administrator or stops being one. At the account's cap of 5 devices a new device signing in with a link
makes room only like this: for an administrator, the device unused longest gives way if it was unused for 24 hours;
for an editor or a viewer, first the device that came in with the same link in the same kind of browser (same
`label`; a browser that keeps no cookie opens the link again), then the device unused longest of those that came in
with the same link and share their `label` with another of them (a leftover from such a browser: the newest device of
each label stays), then the device unused longest if unused for 24 hours, then the device unused longest of those that came in with the same link if unused for 10 minutes (its
`lastSeen` 20 minutes old, as `lastSeen` lags use by up to ten minutes: a device in use is never pushed out this
way). Otherwise `device-limit`. A device that gives way is signed out without ending the link, and the new-device
notice names it (`replaced`).

Of a family link, the newest invite is the one issued last (not the one with the latest `created`, which a clock
stepped back could reorder); making a new one ends every earlier invite of the account.

**`GET /api/admin/accounts`** → `{"accounts": [Account, …]}`, oldest first.

**`GET /api/admin/accounts/{id}`** → the account and its signed-in devices:

```json
{"account": { }, "devices": [{"id": "d8cd24f7b63d0", "label": "Chrome · Android", "created": "2026-12-13T09:00:00Z", "lastSeen": "2026-12-13T09:00:00Z", "current": true}]}
```

`current` is present (`true`) on the device the request comes from. There is no separate devices route.

**`POST /api/admin/accounts`** — create an account with its invite.

```json
{"name": "Nagy Réka", "role": "editor", "lang": "hu", "textSize": "large", "person": "I2"}
```

Only `name` is required (1 to 60 characters). Defaults: `role` `editor`, `lang` `hu`, `textSize` `normal`, no person.

```json
{"account": { }, "invite": {"link": "https://csaladfa.example.org/join#Example_Token-0123456789abcdefghijklmnopqrs", "expires": "2027-01-12T09:00:00Z"}}
```

**The link is shown this once.** It is built from the site's configured address, whatever host the request came
through. No later answer contains it; a lost link is replaced with a new invite. Errors: `400 invalid-input` (`field`
`name`, `role`, `lang`, `textSize` or `person`), `409 person-taken` (`account`: the id of the account that person is
linked to), `409 too-many-accounts`.

**`POST /api/admin/accounts/{id}`** — change name, language, text size, linked person. Absent fields stay; `"person":
""` removes the link. → `{"account": Account}`. Errors as for creating.

```json
{"name": "Nagyné Kiss Réka", "person": "I27"}
```

**`POST /api/admin/accounts/{id}/role`** `{"role": "viewer"}` → `{"account": Account}`. The new role holds from the
account's next request. Between viewer and editor, and when an administrator is demoted, its devices stay signed in
(each gets a new session id, and an admin window it had is closed).

**Making an account an administrator signs it out on all its devices** and ends its invites; the answer then also
carries a fresh invite and the number of devices that were signed out:
`{"account": Account, "invite": {"link", "expires"}, "signedOut": 2}`. Show the link like that of a new account: it is
how the new administrator signs in again, and (if the account has no admin password) the sign-in from which they set
it. A device that was signed in to the account as an editor does not become an administrator's device. `invite` is
absent when nothing changed, on a demotion, and for a disabled account: enabling it later issues no invite either
(see `…/enable`), so after enabling make one with `POST /api/admin/accounts/{id}/invite`.
A demoted administrator's invites end as well (its holder is greeted by name, as for a replaced one), so that an
administrator's link never becomes a family link; a new invite for the account then is one.

Errors: `409 last-admin`, `400 invalid-input`. `last-admin`: there must be another enabled administrator **who can
do admin work**: one with an admin password and a signed-in device or a working invite, or one without a password
whose newest invite still works or who has a device that may still set it (`canSetPassword`). An administrator
account that was never opened and whose invite has run out or was ended, one that is signed out everywhere, and one
that is signed in without a password and can no longer set it, do not count.

**`POST /api/admin/accounts/{id}/disable`** `{}` → `{"account": Account}`. Every device is signed out at once and
the invite is ended. Errors: `409 last-admin` (as above).

**`POST /api/admin/accounts/{id}/enable`** `{}` → `{"account": Account}`. Brings nothing back: the account needs a
new invite.

**`POST /api/admin/accounts/{id}/invite`** `{}` → like creating: `{"account": Account, "invite": {"link", "expires"}}`.
The earlier invite stops working. Signed-in devices stay signed in (for an administrator without an admin password,
the new link opened on one of them signs it in afresh: see `POST /api/join`). Errors: `409 account-disabled`.

**`POST /api/admin/accounts/{id}/invite/end`** `{}` → `{"ended": true, "account": Account}`; `ended` is `false`
when there was no working invite.

**`POST /api/admin/accounts/{id}/devices/{device}/signout`** `{}` → `{"ok": true, "inviteEnded": true}`. That
device's next request gets `401`. If the invite the device signed in with still works (an administrator's for 24
hours after its first use, a family link for 180 days after it was made), it is ended in the same step and `inviteEnded` is `true`: otherwise the device would be back with one
press of the join button. The account's other devices stay signed in; tell the administrator that the account needs
a new invite before it can add a device. `404 not-found` if the account has no such device.

**`POST /api/admin/accounts/{id}/password/clear`** `{}` →
`{"account": Account, "invite": {"link", "expires"}, "signedOut": 1}`. Removes **another** administrator's admin
password (`403 forbidden` for one's own: change it instead; `409 not-admin` if the account is not an administrator,
`409 account-disabled` if it is disabled). In the same step the account is signed out on all its devices and its
invite ends; the link in the answer is the only way back in, and whoever signs in with it sets the new password
(within 24 hours of opening it). Show the link like that of a new account. With no second administrator the way back
is the command line (`familytree admin reset-password`), which does the same.

Every route with `{id}`: `404 not-found` for an account that does not exist.

### Notices

What the administrators' banner shows: a new device signed in, a sign-in refused at the device limit, an admin
password set, wrong admin passwords on a device, changes the audit log has no record of.

**`GET /api/admin/notices`** (`?limit=1…300`, default all kept) → newest first:

```json
{"notices": [{"id": 3, "time": "2026-12-13T09:00:00Z", "kind": "new-device", "account": "a9c0a3c0430", "device": "Chrome · Android",
              "session": "d8cd24f7b63d0", "name": "Nagy Réka"}], "unread": 3}
```

`kind`: `new-device` (with `replaced`, the label of the device it took the place of, when the account was at its
limit, and `invite`, the id of the invite it signed in with; once there are three unread `new-device` notices
about the same account and invite, a further sign-in updates the newest of them instead of adding one: its `count` is the
number of sign-ins it stands for, and `time`, `device`, `session` and `replaced` are those of the last; `count` is
absent for one), `device-limit`, `password-set`, `wrong-password` (the admin password was entered wrongly three times in a
row on the device named; one unread notice per device), `unrecorded-change` (see the audit log below; names no
account). At most 300 notices are kept: when full, the oldest read one goes, then the oldest unread `new-device`
one, and only then the oldest. `name` is the account's display name now (`""` if it is gone or the notice names none). A read notice also
has `read` (time) and `readBy` (account id). `session` is the device id for the sign-out route.

Reading the notices needs the admin role only; marking them as read needs the window, so that a device that is
merely signed in to an administrator's account cannot make a warning disappear.

**`POST /api/admin/notices/read`** `{"ids": [3, 2]}` or `{"all": true}` (exactly one of the two) →
`{"marked": 2, "unread": 1}`. Notices are shared: read by one administrator is read for all.

### Settings

**`GET /api/admin/settings`** → `{"contact": {"name": "Kovács Géza", "phone": "+36 30 123 4567"}}` (both `""`
when none is set).

**`POST /api/admin/settings`** `{"contact": {"name": "…", "phone": "…"}}` → the same. The contact is what the
expired-invite screen shows; both fields `""` remove it. `phone`: digits with the usual separators and an optional
leading `+`, 6 to 15 digits (`400 invalid-input`, `field` `phone`); `name` at most 60 characters.

### The audit log

**`GET /api/admin/audit`** `?limit=1…1000` (default 100) `&before=<seq>` `&account=<account id or cli>`
`&event=<event>` → newest first; for the next page send `before` = the `seq` of the last entry.

```json
{"entries": [{"seq": 14, "time": "2026-12-13T09:00:00Z", "event": "role-change", "outcome": "ok", "actor": "a829fb78160",
              "session": "d345405b6c2c5", "device": "Chrome · Windows", "target": "a9c0a3c0430", "detail": {"from": "editor", "to": "viewer"}}]}
```

`outcome`: `ok`, `refused` (not allowed or not possible), `failed` (a wrong password; a gap). `actor` is an account
id, `cli`, `server`, or absent (nobody signed in). Entries hold ids, route patterns and codes; never a name, a token
or anything from a body.

Entries without an actor (refused presses of the join button, `csrf-refused`) are what somebody who is not signed in
can cause. They are kept in a small log of their own (`logs/refused.jsonl`, two files of 256 kB) so that no number of
them can push an entry about an account out of the audit log proper (`logs/audit.jsonl`, nine files of 1 MB). This
route reads both as one list in the order of `seq`; the two share one run of numbers, so numbers missing from the
list are old refusals that have been rotated away. Events:

| Event | When |
|---|---|
| `bootstrap`, `recovery-invite` | Command line: the first administrator; a fresh invite for an administrator. |
| `sign-in`, `join` | A device signed in; a press of the join button that was refused (`detail.reason`; for an invite that was ended on purpose also `detail.why`: `admin`, `device-signed-out` or `disabled`). |
| `sign-out`, `session-end`, `sign-out-all` | A device signed itself out; an administrator signed a device out; an account was signed out everywhere. |
| `account-create`, `account-update`, `role-change`, `account-disable`, `account-enable` | For a promotion to administrator `role-change` has `detail.devices` (signed out) and `detail.invite`. |
| `invite-create`, `invite-end` | `invite-end` has `detail.reason` `device-signed-out` when the invite ended with a device that was signed out. |
| `step-up`, `password-set`, `password-clear` | The admin password entered (also wrong: `failed`), set or changed (`refused` with `detail.reason` `fresh-link-required` on a device that may not set the first one), cleared (`detail.devices`: signed out). |
| `audit-gap` | Written by the server at start (`actor` `server`, `outcome` `failed`) when the account data on disk is ahead of this log: changes were saved whose entries never reached it, because the server stopped in between or was stopped while the log could not be written. `detail.from` and `detail.to` are the numbers of the missing entries. The administrators also get the notice `unrecorded-change`: look over the accounts and their devices. |
| `contact-set`, `notices-read` | |
| `tree-start` | "Start with yourself" (`detail.person`, `detail.linked`). |
| `tree-import`, `tree-restore`, `tree-revert`, `tree-repair` | The whole tree replaced or changed by an administrator: `detail.snapshot` (the tree before; for `tree-restore` `detail.snapshot` is the one restored and `detail.before` the tree before), `detail.rev`; `tree-import` also `people`, `families`; `tree-revert` `account`, `since`, `reverted`, `skipped`; `tree-repair` `repairs`. |
| `tree-export` | An export was downloaded (`detail.format`, `rev`, `photos`, `missing`); `failed` when it broke off. |
| `snapshot-create`, `trash-restore`, `trash-purge` | `detail.snapshot`; `detail.photo`, `person`; `detail.purged`, `kept`. |
| `media-sweep` | Unattached photos moved to the trash at once (`detail.trashed`, `pending`). |
| `api-refused` | A signed-in account was turned away: `detail.route` (the pattern, e.g. `POST /api/people/{id}/delete`) and `detail.reason` (`forbidden`, `step-up-required`, `not-yours`). |
| `csrf-refused` | A request that would change something came from another site or without the application's header: `detail.route`, `detail.reason`. No actor. |
| `rate-limited` | An account ran into its edit limit: `detail.route`. |

The last three are written at most five at once and then one a minute per account (for `csrf-refused`: five at once
and then one every ten minutes, in all); refused presses of the join button likewise: thirty at once, then one every
ten minutes, counted separately for tokens that match nothing and for invites that are known. `detail.suppressed` on
the next entry counts what was left out. Changes of the tree are not in this log: they are in the tree's own journal
(`GET /api/admin/history`); only the administrators' actions on the tree as a whole are here too.

An entry is written after the change it describes is saved. When the log cannot be written (a full disk), the entry
waits in memory and is written as soon as the disk allows, in order; `/healthz` answers `503` while anything waits,
because a restart in that state would lose it. `detail.lost-before` on an entry counts entries that had to be dropped
from a full waiting list before it.

### The tree as a whole

What the admin page does to the whole tree: import, export, history and revert, snapshots and restore, repair, the
trash. Each action that replaces or bulk-changes the tree (import, restore, revert, repair) first keeps a **forced
snapshot** of the tree as it is, and names it in its answer (`snapshot`): restoring that snapshot takes the action
back. The tree service does the work; these routes answer in codes and numbers and never echo a name, a file name or
anything from the file.

#### Import

**`POST /api/admin/import`** — the body is the file itself: a GEDCOM file (`Content-Type: application/x-gedcom`) or
a ZIP export of this application (`application/zip`). The label is for the cross-origin check only; what the file is,
the server decides from its first bytes. No query (`400 invalid-input`): the file's name is not sent and not kept.
At most 20 MiB for GEDCOM and 32 MiB for a ZIP (the reverse proxy lets 32 MB through); an announced `Content-Length` over that is
refused before the body is read. One analysis at a time (`429 import-busy`, `retryAfter` 5). The file is turned
into a tree only while no photo is being processed (the two each need a large part of the server's memory): the
analysis waits for a photo upload in progress for up to 2 minutes (its route has 180 seconds in the reverse proxy), or as long as
the request lasts, and answers `429 import-busy` (`retryAfter` 5) if it does not finish in that time.

The routes that build a second whole tree in memory (the import's confirmation, `snapshots/restore`, `repair`, and
the dry run of `history/revert` when there is something to revert) have the 60 seconds that the server and the
reverse proxy give every ordinary route. They wait for a photo upload in progress for at most 25 seconds; if the photo pipeline is
still busy, or if the work has not reached the point of replacing the tree within 45 seconds of the request, they
answer `429 import-busy` (`retryAfter` 5) and **nothing has changed** (an import's token stays good: send the
confirmation again). The tree is never replaced after the request has ended, so a confirmation that failed in the
page never turns out to have been carried out.

The file is analysed in memory; **nothing changes**. The answer says what it holds and what would happen:

```jsonc
{
  "token": "3f9c0d1e2a4b5c6d7e8f90a1b2c3d4e5",   // for the confirmation; only this administrator can use it
  "expires": "2026-12-13T09:30:00Z",           // 30 minutes; one import waits at a time
  "format": "gedcom",                          // or "zip"
  "size": 18234, "sha256": "…",
  "charset": "Windows-1250",                   // what the file was written in: UTF-8, UTF-16LE, UTF-16BE, ANSEL, Windows-1250, Windows-1252
  "source": {"system": "GRAMPS", "version": "5.1.6", "product": "Gramps", "gedcom": "5.5.1"},
  "people": 312, "families": 98,
  "other": {"SOUR": 4, "NOTE": 12},            // other records, by tag, kept as they are
  "photos": {"referenced": 40, "inFile": 40, "stored": 0, "missing": 0},
  "repairs": [{"stage": "file", "code": "charset", "count": 1, "info": true},
              {"stage": "tree", "code": "uid-added", "count": 312, "info": true},
              {"stage": "file", "code": "damaged-line", "count": 2}],
  "warnings": [{"code": "date-format", "severity": "warning", "records": ["I12"]}],
  "replaces": {"people": 0, "families": 0, "rev": 0}   // the tree it would replace (all zero: the tree is empty)
}
```

`repairs` are by code with how often (`info`: a plain conversion, not damage); the page explains each code.
A family link written on one side only is completed when that makes nobody their own ancestor, else removed
(`one-sided-link-removed`). A link is searched for a loop only when the file's links, both sides counted, already
run round a loop through it; a file without such loops, however large or deep, needs no search at all. The searches
have a work budget of 65,536 steps plus 16 for every person and family. Once it is spent, the links still waiting
for a check are removed rather than completed (removing never makes a loop), so only a file whose links run round
loops can lose links that way.
`photos`: `referenced` by the file, `inFile` (in the ZIP), `stored` (already on the site), `missing` (referenced but
neither in the ZIP nor on the site: the person keeps the reference, the picture is not shown). The first import into
an empty tree is the same two steps.

Refusals (nothing changes): `422 import-gedcom7` (GEDCOM 7: export 5.5.1 from the other program), `422
import-not-gedcom`, `422 import-charset` (a character set the server cannot read with certainty), `422 import-syntax`,
`422 import-zip` (a ZIP that is not our export: an entry other than `tree.ged` and `media/<sha256>.jpg`, a photo
whose content is not its name, no `tree.ged`), `422 import-invalid-tree` with `problems` (`[{code, severity,
records}]`: an ancestor loop, …), `413 import-too-large` (`maxGedcom`, `maxZip`; also a file within those limits
whose tree, written out the way the server keeps it, would be over 20 MiB, a million lines or 200,000 records: the
server could not read it back), `507 storage-full`, `400 body-incomplete`.

**`POST /api/admin/import/confirm`** `{"token": "…"}` → the import is carried out: the forced snapshot, then the file
replaces the tree (accounts stay linked to their people by `_UID`):

```json
{"rev": 41, "seq": 17, "snapshot": "20261213T090000.000Z-forced-import.ged.gz", "state": "ready", "people": 312, "families": 98}
```

`snapshot` is the tree before: **undo import** is `POST /api/admin/snapshots/restore` with it. `409 stale-revision`
when the tree changed after the analysis (analyse again); `409 import-token` for a token that is unknown, expired,
used, or another administrator's; `429 import-busy` (see above: nothing done, the token stays good). `{"token": "…", "cancel": true}` →
`{"cancelled": true}` drops the analysed import; only the administrator who made the analysis can, with its token
(`409 import-token` otherwise, and the import stays).

#### Export

**`GET /api/admin/export?format=ged`** or **`?format=zip`** → a download (`Content-Disposition: attachment;
filename="csaladfa-2026-12-13.zip"`, `Cache-Control: no-store`). `ged`: `tree.ged` as it is (`application/x-gedcom`,
header `X-FT-Rev`). `zip`: `tree.ged` and `media/<id>.jpg` of every photo it refers to, streamed
(`application/zip`); never the accounts, the journal, settings or logs. It is the tree as it was when the export
began, whatever changes meanwhile. A photo that cannot be found is left out (`missing` in the audit entry). If the
archive breaks off, the connection is cut, so the download fails rather than ending as if whole. There is no time
limit on the whole download, only on a pause of 60 seconds; every few seconds the download asks again whether the
device is still signed in to an administrator's account (the admin window is not asked again), and if not it is cut
off the same way. The same holds for `GET /api/admin/snapshots/{name}`. Anything else in the query: `400 invalid-input`
(`field` `format`). A `HEAD` request is `404 not-found`: the export is made only for a download (and only a download
is audited); the same holds for `GET /api/admin/snapshots/{name}`.

#### History and revert

**`GET /api/admin/history`** `?limit=1…500` (default 50) `&before=<seq>` `&account=<account id or cli>`
`&record=<person or family id>` → newest first; for the next page send `before` = the last `seq`.

```json
{"entries": [{"seq": 17, "time": "2026-12-13T09:00:00Z", "account": "a9c0a3c0430", "name": "Nagy Réka",
              "kind": "change", "op": "add-child", "rev": 41, "people": ["I12", "I40"], "families": ["F3"],
              "undoneBy": 19}]}
```

`kind`: `change`, `start`, `undo`, `revert`, `import`, `restore`, `repair`, `external` (the file was changed while
the server was down). `account` is `""` for `external`, `name` the account's name now (`""` if gone). `undoneBy`
(the undo or revert that took it back), `undoes` (for an undo or revert), `person` and `family` (what the operation
created, linked, edited or deleted: the new relative of an `add-…`, so that the page can say whom it was), `snapshot` (the tree before an import,
restore, repair, or a change too large for the journal: `bulk`), `note` (for a restore: the snapshot restored) appear
when they apply.

**`POST /api/admin/history/revert`** — "take back everything account X did since T". First the dry run:
`{"account": "a9c0a3c0430", "since": "2026-12-12T00:00:00Z", "dryRun": true}` → what would happen, nothing changes:

```json
{"dryRun": true, "rev": 44, "reverted": [21, 18, 17], "skipped": [{"seq": 20, "op": "edit-person", "reason": "conflict"}], "snapshot": ""}
```

Then the real run against the dry run's revision: `{"account": …, "since": …, "rev": 44}` → the same lists (they are
the same as the dry run's when the tree has not moved; if it has, `409 stale-revision`: dry-run again), with `rev`
now and `snapshot` (the tree before; restoring it takes the whole revert back). `reverted` newest first; `skipped`
reasons: `conflict` (somebody changed the same records since), `cycle`, `invalid`, `replaced` (made before an import,
restore or repair), `photo-gone` (the change took a photo away that has been deleted from the trash since). Exactly one of `dryRun` and `rev` (`400 invalid-input`, `field` `dryRun`). The dry run can answer `429 import-busy`
(see "Import"): it works on a copy of the whole tree.

#### Snapshots

**`GET /api/admin/snapshots`** → newest first:
`{"snapshots": [{"name": "20261213T090000.000Z-forced-import.ged.gz", "time": "…", "kind": "forced", "reason": "import", "size": 52311}]}`.
`kind` `daily` or `forced`; `reason` of a forced one: `import`, `restore`, `revert`, `repair`, `bulk`, `manual`.

**`POST /api/admin/snapshots`** `{}` → `{"snapshot": {…}}`: one now (`manual`).

**`POST /api/admin/snapshots/restore`** `{"snapshot": "<name>"}` → as the import's confirmation (`rev`, `seq`,
`snapshot` = the tree before, `state`, `people`, `families`). The whole tree goes back; the history keeps everything,
and the restore itself can be taken back with its own `snapshot`. `404 not-found` (`field` `snapshot`), `422
snapshot-invalid`, `400 invalid-input` for a name of the wrong form, `429 import-busy` (see "Import": nothing done).

**`GET /api/admin/snapshots/{name}`** → a download of the tree file it holds (`application/x-gedcom`,
`filename="csaladfa-<name without .gz>"`). `404 not-found` (also for `HEAD`).

#### A tree that needs an administrator

**`POST /api/admin/repair`** `{}` — the way out of `needs-admin` that keeps the file (the other ways are an import or a
restore): what can be fixed without guessing is fixed (canonical form, missing `_UID`s, one-sided family links), after
a forced snapshot:

```json
{"rev": 12, "seq": 9, "snapshot": "20261213T090000.000Z-forced-repair.ged.gz", "state": "ready", "people": 2, "families": 0,
 "repairs": [{"stage": "tree", "code": "uid-added", "count": 2, "info": true}]}
```

`seq` 0: there was nothing to repair. `409 repair-failed` with `problems` when the tree still would not be valid
(nothing is written; import or restore instead); `422 import-gedcom7` for a GEDCOM 7 file; `429 import-busy` (see
"Import": nothing done).

#### The site's status

**`GET /api/admin/status`** (admin role, no window) — the admin page's status block and the banner:

```jsonc
{
  "alerts": ["needs-admin", "backup-overdue"],   // [] when all is well
  "tree": {"state": "needs-admin", "rev": 7, "writable": false, "people": 2, "families": 0,
           "loadProblem": "uids",                // why tree.ged is not accepted: not-canonical, gedcom-version, uids, unreadable; "" when it is
           "problems": [{"code": "…", "severity": "error", "records": ["I1"]}],
           "journalBadLines": 0, "journalSetAside": 0, "pendingMedia": 0, "snapshotsDropped": 0},
  "accounts": {"unavailable": false, "damaged": [], "dropped": 0, "unsaved": false, "saveErrors": 0, "auditErrors": 0, "auditPending": 0},
  "backup": {"expected": true, "lastOk": "…", "lastOffsiteOk": "…",
             "last": {"time": "…", "outcome": "ok", "offsite": "ok", "bundles": 14, "photos": 1203, "bundleBytes": 734003},
             "lastBundle": {"time": "…", "rev": 7, "files": 40, "bytes": 1234567, "state": "ready"}, "overdue": false, "due": "…"},
  "storageFull": false,
  "version": "1.0.0",
  "started": "2026-12-13T08:00:00Z",              // when this server process started
  "now": "2026-12-13T09:00:00Z"                   // the server's clock: the uptime is now − started
}
```

`alerts`: `needs-admin`, `backup-overdue`, `backup-failed`, `backup-offsite-failing`, `journal-damaged` (lines of
the journal could not be read, or journal files were set aside, at the last start: the history has a gap),
`accounts-damaged` (account files set aside or entries ignored at start), `not-saved` (something in effect is in
memory only: do not restart), `storage-full`, `photos-waiting` (photos that should have moved between `media/` and the trash but could not, because the receiving folder is full; the hourly upkeep tries again),
`snapshots-dropped`. `backup` is `null` when the server keeps no backup record; its fields are those of `familytree
backup --status`. `backup.last` holds codes and numbers only, never the host's words: a failed run has `stage`, where
it stopped (`start`, `disk-space`, `bundle`, `bundle-check`, `photos`, `pruning`, `image`, `offsite`, `record`, or
`unknown`); a good run may have `bundles` (kept on the host), `photos` and `bundleBytes` (the newest bundle). Whatever
else the host script said (a path, a bucket name, a command's output) is not kept, so it cannot reach the page.

#### The trash

A photo no person has any more goes to the trash; after 30 days (`purgeFrom`) the hourly upkeep deletes it, unless
a kept snapshot still mentions it.

**`GET /api/admin/trash`** → the most recently trashed first:

```json
{"photos": [{"id": "9f2c…", "trashed": "2026-12-13T09:00:00Z", "size": 81234, "purgeFrom": "2027-01-12T09:00:00Z", "snapshots": 1,
             "released": {"seq": 22, "time": "…", "account": "a9c0a3c0430", "name": "Nagy Réka", "kind": "change", "op": "remove-photo", "people": ["I12"]}}]}
```

`released`: the change that let go of it (who, when, from whom), `null` when the journal no longer knows.
`snapshots`: how many kept snapshots mention it.

**`GET /api/admin/trash/{id}`** → the photo (`image/jpeg`, no-store) to look at. `404 not-found`.

**`POST /api/admin/trash/restore`** `{"rev": 44, "photo": "<id>", "person": "I5"}` → a `Change`: the photo goes back
to that person (last of their photos, or the main one if it is their first) and out of the trash. An ordinary change:
undo takes it back. `404 not-found` (`field` `photo`) if it is not in the trash.

**`POST /api/admin/trash/purge`** `{"photos": ["<id>", …]}` or `{"all": true}` → deleted now, in spite of the 30 days:
`{"purged": ["<id>"], "kept": [{"id": "<id>", "reason": "snapshot", "snapshots": 1}]}`. A photo a kept snapshot still
mentions is **kept** (restoring that snapshot would otherwise miss it): it goes when the snapshot is gone. So is a
photo whose removal its author can still undo (`reason` `undo`: the change that let go of it is the latest one of
the people it touched): it goes once somebody has changed those people since, or after the 30 days. Other
`reason`s: `in-tree` (somebody has it again), `not-in-trash`, `failed`. `503 needs-admin` while the tree is in
doubt.

**`POST /api/admin/media/sweep`** `{}` (admin + window, edit limit) → every photo in the photo store that **nobody**
in the tree has (uploads never attached, leftovers) goes to the trash now instead of a day after its upload:
`{"trashed": ["<id>", …], "pending": 0}`. `pending`: photos that stay where they are because the trash is full (the
hourly upkeep tries again). From the trash, purge deletes them. A photo being attached at that very moment is swept
too (its attachment answers `404 not-found`; the page sends it again). Audited as `media-sweep` (`trashed`,
`pending`). `503 needs-admin` while the tree is in doubt.

#### Storage

**`GET /api/admin/storage`** (admin role, no window) → the storage meter, in bytes:

```json
{"quota": 10737418240, "used": 81234567, "diskFree": 7340032000, "minFree": 2147483648,
 "folders": {"media": {"used": 80000000, "cap": 9663676416}, "snapshots": {"used": 812345, "cap": 1073741824}, "tree": {"used": 52311, "cap": 107374182}, "…": {}},
 "counts": {"people": 312, "families": 98, "photos": 40, "photosReferenced": 41, "trash": 2, "accounts": 12, "snapshots": 9}}
```

`folders` add up to `used`: `media`, `trash`, `cache`, `imports`, `journal`, `snapshots`, `state`, `logs`, and
`tree` (`tree.ged` and the other files at the top of the data folder); `cap` is each folder's share of the quota.
`diskFree` `-1` when unknown; below `minFree` nothing is written (`507 storage-full`). `photos`: files in `media/`;
`photosReferenced`: photos the tree refers to.

### About

**`GET /api/about`** (every signed-in member) → `{"version": "1.0.0", "people": 312, "photos": 40}`: the version and
two numbers the tree shows anyway (`photos`: photos the tree refers to). Everything else about the site is for
administrators.

---

## Error codes

| Status | Code | Extra fields | Meaning |
|---|---|---|---|
| 400 | `invalid-json` | | The body is not one JSON object with only fields the route knows, of the right types. |
| 400 | `invalid-utf8` | | The body is not valid UTF-8. |
| 400 | `body-incomplete` | | The body ended early. |
| 400 | `invalid-input` | `field` (where known) | A value is missing or not acceptable. For facts of a person (`facts`, `new`) `field` is the name of the field of Facts at fault (`given`, `surname`, `marriedName`, `sex`, `birth`, `death`, `birthPlace`, `deathPlace`, `note`), or `name` when given name and surname together are refused (both empty, or too long together). |
| 400 | `password-too-short` | `min` | |
| 400 | `password-too-long` | `max` | |
| 400 | `password-weak` | | |
| 401 | `not-signed-in` | | No session, or it ended (signed out, account disabled, expired, device replaced). |
| 403 | `forbidden` | | The account's role does not allow it. |
| 403 | `step-up-required` | | Administrator without the admin window: ask for the admin password. |
| 403 | `not-yours` | | Delete: not a person the editor added in the last 24 hours. Undo: not the caller's latest change. |
| 403 | `wrong-password` | `retryAfter` | |
| 403 | `fresh-link-required` | | An administrator without an admin password, on a device that may not set the first one: that takes a new invite. |
| 403 | `cross-origin` | | The request did not come from the application's page. |
| 403 | `request-header-missing` | | No `X-FT-Request: 1`. |
| 404 | `not-found` | `field` (`photo`, where it is the photo) | No such route, person, family, account, device or stored photo. |
| 409 | `stale-revision` | `rev` | The tree changed since `rev`; nothing was done. |
| 409 | `cycle` | | Somebody would become their own ancestor, spouse or sibling. |
| 409 | `family-full` | | Both parent places of the family are taken. |
| 409 | `already-linked` | | They are related this way already. |
| 409 | `not-linked` | | The person is not in that family. |
| 409 | `choose-family` | `families` | Which of the person's families? Ask "who is the other parent?". |
| 409 | `both-have-parents` | | Two existing people with parents of their own cannot be made siblings in one step. |
| 409 | `undo-conflict` | | The records of the change were changed since. |
| 409 | `photo-gone` | | An undo would bring back a photo that has been deleted since. |
| 409 | `photo-unattached` | `max` | Too many uploads of the account that nobody has been given: see `POST /api/media/upload`. |
| 409 | `nothing-to-undo` | | |
| 409 | `tree-not-empty` | | "Start with yourself" on a tree that has people. |
| 409 | `last-admin` | | The only administrator who can do admin work (see `POST /api/admin/accounts/{id}/role`) cannot be disabled or demoted. |
| 409 | `not-admin` | | The account is not an administrator: it has no admin password to remove. |
| 409 | `account-disabled` | | No invite for a disabled account. |
| 409 | `too-many-accounts` | | 500 accounts. |
| 409 | `no-password` | | The account has no admin password to enter. |
| 409 | `person-taken` | `account` | The person is linked to another account. |
| 409 | `import-token` | | The import token is unknown, expired, used, or was not made by this administrator. |
| 409 | `repair-failed` | `problems` | The repair could not make the tree valid; nothing was written. |
| 412 | `precondition-failed` | | A photo's `If-Match`/`If-Unmodified-Since` does not hold. |
| 413 | `photo-too-large` … `photo-failed` | | The errors of an upload: see `POST /api/media/upload`. |
| 413 | `body-too-large` | | More than 256 kB. |
| 413 | `import-too-large` | `maxGedcom`, `maxZip` | An import over its limit (bytes). |
| 415 | `unsupported-media-type` | | `Content-Type` is not exactly `application/json` (for the upload: one of its three image types). |
| 416 | `range-not-satisfiable` | | A photo's `Range` lies outside it. |
| 422 | `import-gedcom7`, `import-not-gedcom`, `import-charset`, `import-syntax`, `import-zip` | | An import refused: see "Import". |
| 422 | `import-invalid-tree` | `problems` | The file is a tree that would not be valid (a loop, …). |
| 422 | `snapshot-invalid` | | The snapshot cannot be read back as a tree. |
| 429 | `rate-limited` | `retryAfter` | Join or edit limit. |
| 429 | `too-many-attempts` | `retryAfter` | An admin password attempt during the wait after a wrong one. |
| 429 | `import-busy` | `retryAfter` | Another import is being analysed right now, or a photo is being processed and the import, restore, repair or revert dry run could not get the memory in time; nothing was changed. |
| 500 | `internal` | | A bug; details are in the server log only. |
| 503 | `needs-admin` | | The tree is read-only until an administrator has repaired it. |
| 503 | `unavailable` | | The account data cannot be read (also on `GET /api/public`), or the server is shutting down. |
| 507 | `storage-full` | | The quota is used up or the disk is below its floor, or the tree would grow beyond what the server can read back (20 MiB, a million lines, 200,000 records); nothing was changed. |
| 507 | `not-saved` | | A sign-out, disabling or similar **is in effect** but could not be written to disk yet. The server tries again every 20 seconds and at every later change; until one of them succeeds `/healthz` answers `503`, and a restart of the server would undo the action. Tell the administrator that it worked but that the disk is full, and that the server must not be restarted before space is freed. |

Outside `/api/`: a request that did not come through the reverse proxy (no proxy secret) or names another host gets a bare
`403`/`421` in plain text, after which the server closes the connection; `/healthz` answers `ok` (or `503`
`unavailable`) in plain text. Neither is part of this contract; see "Answers that do not come from the application"
for what the page makes of anything that is not JSON.
