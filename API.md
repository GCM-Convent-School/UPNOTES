# Study Portal API (v1)

Base URL: your portal address, e.g. `https://notes.yourschool.in`. Interactive reference: `/api/docs`. Machine-readable spec (Postman, Swagger, code generators): `/api/v1/openapi.json`.

## Setup for the other application
1. Sign in at `/admin` → **API tokens** → name the app, pick **Read only** or **Read & write**, and press **Generate token**. It is shown once; revoke it there any time.
2. If the other app is a **web app calling from the browser**, set `CORS_ORIGINS=https://other-app.example.com` in `.env`. Server-to-server and mobile apps don't need CORS.
3. Behind a reverse proxy set `PUBLIC_BASE_URL=https://notes.yourschool.in` and `TRUST_PROXY=1`.
4. Send the token on every request: `X-API-Key: <token>` (or `Authorization: Bearer <token>`).

A token is required for every endpoint except `health` and the spec. Keys listed in `API_KEYS` in `.env` still work, as read-only. A token created by a teacher stops working when that admin account is removed.

## Conventions
- Success: `{"data": ..., "meta": {page, limit, total, total_pages}}` (`meta` only on paged lists).
- Error: `{"error": {"code": "not_found", "message": "..."}}` with HTTP 400/401/403/404/409/413/429.
- Paging: `?page=1&limit=20` (limit max 100). Rate limit: 120 requests/minute per key (headers `X-RateLimit-*`, `Retry-After`).
- `material` is one of `notes`, `papers`, `revision`, `worksheets`, `qbank` (Question Bank).
- `year`, `difficulty` (`easy`|`medium`|`hard`) and `author` are `null` when not set. Year is required when uploading a past paper; difficulty and author are optional.
- Every file has `view_url` (inline PDF) and `download_url` (attachment, counts a download). **These two URLs are public** – no key needed – so you can put them straight into a link, `<a download>`, an `<iframe>`/PDF viewer, or a mobile download manager. They support HTTP Range.

## Endpoints
| Method & path | Purpose |
|---|---|
| `GET /api/v1/health` | Liveness (no key) |
| `GET /api/v1/stats` | Totals, counts per material, last sync |
| `GET /api/v1/material-types` | The five types with counts |
| `GET /api/v1/folders/{id}` | Open a folder (`root` = top). Returns breadcrumbs, sub-folders, paged files. Params: `type`, `sort`, `page`, `limit` |
| `GET /api/v1/files` | Search/list files. Params: `q`, `type`, `class`, `subject`, `year`, `difficulty`, `author`, `date` (`week`\|`month`\|`3months`\|`year`), `folder`, `sort` (`name`\|`new`\|`popular`), `page`, `limit` |
| `GET /api/v1/filters` | Dropdown options with counts: `classes`, `subjects`, `types`, `dates`. Same filter params as `/files`; each list ignores its own filter. Use it to build class/subject/type/date dropdowns |
| `GET /api/v1/files/{id}` | One item + breadcrumbs |
| `POST /api/v1/files/{id}/view` | Record a view (use when your app opens a PDF in its own reader) |
| `GET /api/v1/trending?limit=10` | Most viewed/downloaded |
| `GET /api/v1/recent?limit=10` | Newest uploads |
| `GET /api/v1/notices` | Current notices |
| `POST /api/v1/sync` ✎ | Start a Drive sync now |
| `GET /api/v1/sync` | Sync status/history (error details only for read & write) |
| `POST /api/v1/files` ✎ | Upload PDFs (multipart: `file`, `class`, `subject`, `type`, `year` (past papers), optional `difficulty`, `author`, `title`) |
| `PATCH /api/v1/files/{id}` ✎ | Change `name`, `class`, `subject`, `type`, `year`, `difficulty` or `author` |
| `DELETE /api/v1/files/{id}` ✎ | Delete any file; its Google Drive copy goes to the Drive trash (30 days to recover) |
| `GET /api/v1/export` | Every file as one JSON document; same filters as `/files` (`year`, `subject`, `class`, `type`, `difficulty`, `author`, `q`), `download=1` to save it |
| `POST /api/v1/notices` ✎ | Post a notice (`title`, `body`, optional `pinned`, `expires`) |
| `DELETE /api/v1/notices/{id}` ✎ | Delete a notice |
| `POST /api/v1/notices/{id}/pin` ✎ | Pin or unpin (`pinned`) |

✎ needs a **read & write** token.

## Examples
```bash
KEY=your-key; BASE=https://notes.yourschool.in

# Browse: top-level classes, then into a folder
curl -H "X-API-Key: $KEY" $BASE/api/v1/folders/root
curl -H "X-API-Key: $KEY" "$BASE/api/v1/folders/FOLDER_ID?type=notes&limit=50"

# Search past papers about maths
curl -H "X-API-Key: $KEY" "$BASE/api/v1/files?q=maths&type=papers"

# The whole library, or a slice of it
curl -H "X-API-Key: $KEY" "$BASE/api/v1/export?year=2025&subject=Science"

# Delete a file, here and in Google Drive
curl -X DELETE -H "X-API-Key: $KEY" $BASE/api/v1/files/FILE_ID    # read & write token

# Refresh right after a teacher uploads
curl -X POST -H "X-API-Key: $KEY" $BASE/api/v1/sync    # read & write token
```
```js
// JavaScript / React Native
const r = await fetch(`${BASE}/api/v1/files?q=chemistry&limit=10`, { headers: { 'X-API-Key': KEY } });
const { data, meta } = await r.json();
data.forEach(f => console.log(f.title, f.material_label, f.download_url));
```
Class and subject are worked out from the Drive folder names (a folder like `Class 10`, then the next folder such as `Science`), so keep that layout.

Item shape: `id, type, name, title, parent_id, path, class, subject, year, difficulty, author, material, material_label, size_bytes, modified_at, views, downloads, item_count (folders), view_url, download_url`.

## Keep the key safe
A token embedded in a public website or app can be read by anyone. Put only **read-only** tokens in browser or mobile apps; keep read & write tokens on a server. Never put `ADMIN_TOKEN` in client code.
