# API

JSON over HTTP under `/api/v1`. Authenticate with the session cookie (browser), `Authorization:
Bearer <app password>` (`pf_…`), Basic auth with an app password, or a Pocket Core token (`pcd_`,
`pcu_`, `pco_`; `pcx_` link tokens within their scope, see [webdav.md](webdav.md)).

Places are *spaces*: `home` (your files), `mount:<id>`, `share:<id>`. Paths inside a space look like
`/Documents/report.pdf`.

## Files

| Call | What |
| :--- | :--- |
| `GET /spaces` | Places you can open: home, mounts, shares with you (`perm` view/edit) |
| `GET /fs/list?space=&path=&hidden=` | `{space, path, entry, entries[], writable}`; entries carry `starred` and (home) `shared` |
| `GET /fs/stat?space=&path=` | One entry |
| `GET /fs/raw?space=&path=&dl=1` | The file (ranges; `dl=1` as attachment) |
| `GET /fs/raw?space=&path=&as=text` | The file's readable text (`text/plain`): text files as they are (first 500 KiB), PDF, DOCX/XLSX/PPTX, OpenDocument and EPUB extracted like the search index; 422 with a reason for scans, pictures and other binaries. Pocket Core's `pocket_files_read_text` asks for this |
| `GET /fs/zip?space=&path=…&path=…&name=` | Zip of files and folders, streamed |
| `GET /export.zip` | All of My files as one zip, streamed (Pocket Move; not mounts or shares) |
| `POST /import` | Multipart `file` = a zip, unpacked into `Moved in YYYY-MM-DD` in My files; files already there with the same content are skipped (Pocket Move) |
| `GET /pocket/portable` | What Pocket Move may copy out and bring in |
| `GET /pocket/records` | For Pocket Insights (link scope `pocket:records`, nothing else): the metadata of your files in My files, cut down in the app to the listed fields (`id`, `name`, `mime`, `size`, `folder` inside My files, `created_at`, `modified_at`, `shared`), never their contents, where they sit on the server or a share link. The 50,000 most recently changed (`meta.window`); `id` is the file's address (`/file/<id>`) |
| `GET /pocket/search?q=&limit=` | For Pocket Search: the same search as `GET /search`, in the shape every Pocket app answers in → `{items: [{id: "<space>:<path>", title, snippet, kind: "file"\|"folder", date, url}]}`. `snippet` is the text found (plain, no marks) or where the file is (`My files/Papers`); `url` opens it in the app |
| `GET /pocket/widget` | For Pocket Hub: the six files changed last in My files, your drives and the folders shared with you (not mounts) → `{line: "3 files changed today", metrics: [{label: "Files", value}, {label: "Space used", value}], items: [{id, title, detail: "today · Papers", url}], url}`. Read from the search index; the totals are the last ones counted for the sidebar |
| `GET /pocket/attach?q=&kind=file&accept=&limit=&cursor=` | For Pocket Core's "Attach from Pocket" picker (link scope `pocket:attach`): your files, the newest first without words (My files, your drives, folders shared with you; not mounts), else what `GET /search` finds (mounts too); files only, in the types asked for (`accept=image/*,application/pdf`) → `{items: [{id, kind: "file", title, sub: "My files/Papers", mime, size, date, url: "/file/<id>", thumb}], next}`; `next` goes back as `cursor` |
| `GET /pocket/attach/{id}/thumb` | A JPEG of at most 320 px of a picked picture (JPEG/PNG/GIF/WebP) |
| `GET /pocket/backlinks?kind=file\|folder&id=` | What in your other Pocket apps links to one of your files or folders ("Linked from"), from Pocket Core |
| `GET /items/{id}` | Where an address points (`{id, kind, space, path, name, is_dir, url}`); 404 when it is gone or you can no longer open it. The web app opens `/file/<id>` and `/folder/<id>` with it |
| `GET /items?space=&path=` | The id a file or folder has (`{id: 0}` when nothing asked for it yet) |
| `POST /items` `{space, path}` | Give a file or folder its address ("Copy link") → as `GET /items/{id}` |
| `GET /fs/thumb?space=&path=&size=` | JPEG thumbnail of a JPEG/PNG/GIF/WebP |
| `PUT /fs/upload?space=&path=<folder>&name=<name or sub/path>&conflict=rename\|overwrite\|skip\|fail&mtime=<ms>` | Body = the file |
| `POST /fs/uploads` `{space, path, name, size, conflict, mtime}` | Start a file sent in pieces (for proxies that cap a request, e.g. Cloudflare's 100 MB): `{id, chunk_mb}` |
| `PUT /fs/uploads/{id}?offset=<bytes>` | Body = the next piece (up to `chunk_mb` MB): `{size}` stored so far; 409 `{size}` when the offset is off |
| `POST /fs/uploads/{id}/finish` | Put the file in its folder once every byte is in (same answer as `PUT /fs/upload`); `DELETE /fs/uploads/{id}` gives up |
| `POST /fs/mkdir` `{space, path}` | New folder (parents too) |
| `POST /fs/rename` `{space, path, name}` | |
| `POST /fs/move` / `POST /fs/copy` `{space, paths[], to_space, to_path, conflict}` | Per-item results `[{from, to, error}]` |
| `POST /fs/delete` `{space, paths[], permanent}` | Homes and shares → trash; mounts → gone |
| `POST /fs/text` `{space, path, content}` | Save a text file |
| `GET /fs/search?space=&path=&q=` | Names containing all words, below path (time-boxed, 300 max) |
| `GET /fs/usage?space=&path=` | `{files, size}` below path |
| `GET /stars` · `PUT /stars` `{space, path, on}` | Pinned items |
| `GET /trash` · `POST /trash/{id}/restore` · `DELETE /trash/{id}` · `DELETE /trash` | Your trash |

## Sharing

| Call | What |
| :--- | :--- |
| `GET /people` | Everyone on the box (id, name, email) |
| `GET /shares` | `{by_me[], with_me[]}` |
| `GET /shares/path?path=` | Your share of a home path (empty when none) |
| `PUT /shares/path` `{path, members:[{user_id, perm}], everyone_perm, note}` | Set it; no members and no everyone removes it |
| `DELETE /shares/{id}` | Stop sharing |
| `GET /mounts` · `POST /mounts` · `PUT /mounts/{id}` · `DELETE /mounts/{id}` | Admins: `{name, path, read_only, everyone_perm, access:[{user_id, perm}]}` |
| `GET /mounts/browse?path=` | Admins: folders below `MOUNT_ROOTS` |

## Links (sends)

| Call | What |
| :--- | :--- |
| `GET /sends` · `GET /sends/{id}` | Yours, with `url`, `available`, `reason`; one with its download `log` |
| `GET /sends/visits?link=&before=` | Who opened your links, newest first (100 a page; `before` = last `id`): time, IP, place (Cloudflare + DB-IP), `network`, language, time zone, referrer, user agent read as `browser`/`os`/`device`/`model`/`app`, the `files` taken and `bytes` sent, `nth` download, `hidden` (tor \| relay \| vpn \| likely_vpn) with `hidden_why` |
| `POST /sends` | `{kind: files\|note\|live, encrypted, label, expires: 5m\|1h\|1d\|7d\|30d\|never, max_downloads, notify, password}`; files/note: `files:[{expected, name, type}]` (+ `meta`, `auth_hash`, `password_salt` when encrypted); live: `live:{space, paths[]}` |
| `PUT /sends/{id}/files/{idx}?offset=` | Append a piece (a retried piece truncates back to its offset) |
| `POST /sends/{id}/finish` | Ready when every file has its announced size |
| `PUT /sends/{id}` `{label, expires (or "now"), max_downloads, notify}` | Change limits |
| `DELETE /sends/{id}` | Kill it |
| `POST /sends/{id}/email` `{to: ["a@x, b@y"], message, link}` | Email it from your mail account; encrypted links need `link` (the whole link with its key, used once, never stored) |

Public (no sign-in; also on `PUBLIC_PORT`): `GET /public/sends/{id}`, `POST /public/sends/{id}/open`
`{auth}` or `{password}` (+ optional `tz`, `ref` for the owner's download log) → `{ticket, …}`, `GET /public/sends/{id}/files/{idx}?t=`, live links
`GET /public/sends/{id}/live/list|file|zip?t=&path=`.

## Upload links (requests)

| Call | What |
| :--- | :--- |
| `GET /requests` · `POST /requests` · `PUT /requests/{id}` · `DELETE /requests/{id}` | `{title, message, space, path, expires, max_files, max_file_mb, password, notify, closed}` |
| `POST /requests/{id}/email` `{to, message}` | Email the upload link |

Public: `GET /public/requests/{id}` (→ `token` unless a password is set), `POST …/unlock {password}`,
`POST …/uploads {token, name, size, from}` → `{id}`, `PUT …/uploads/{uid}?offset=&token=` (pieces of up
to `PUBLIC_CHUNK_MB`), `POST …/uploads/{uid}/finish {token}`.

## Account and box

`GET /auth/status`, `POST /auth/login`, `POST /auth/setup`, `POST /auth/logout`, `GET|PUT /auth/me`,
`GET|POST /tokens`, `DELETE /tokens/{id}`, `GET|PUT /settings`, `GET /settings/system`,
`POST /notify/test`, `POST /email/test {to}`, `GET|POST /users`, `PUT|DELETE /users/{id}` (admins), `GET /backup` (admins,
single-person boxes), `GET /changes` (a stamp that moves on every change).

`GET /healthz`, `GET /readyz`, `GET /metrics`.
