# Study Portal API (v1)

Base URL: your portal address, e.g. `https://notes.yourschool.in`. Interactive reference: `/api/docs`. Machine-readable spec (Postman, Swagger, code generators): `/api/v1/openapi.json`.

## Setup for the other application
1. In the portal's `.env` set `API_KEYS=<long-random-key>` (several keys allowed, comma-separated – one per app).
2. If the other app is a **web app calling from the browser**, set `CORS_ORIGINS=https://other-app.example.com`. Server-to-server and mobile apps don't need CORS.
3. Behind a reverse proxy set `PUBLIC_BASE_URL=https://notes.yourschool.in` and `TRUST_PROXY=1`.
4. Restart the portal. Send the key on every request: `X-API-Key: <key>` (or `Authorization: Bearer <key>`).

If `API_KEYS` is empty the read-only endpoints are open (same data the student site shows).

## Conventions
- Success: `{"data": ..., "meta": {page, limit, total, total_pages}}` (`meta` only on paged lists).
- Error: `{"error": {"code": "not_found", "message": "..."}}` with HTTP 400/401/404/409/429.
- Paging: `?page=1&limit=20` (limit max 100). Rate limit: 120 requests/minute per key (headers `X-RateLimit-*`, `Retry-After`).
- `material` is one of `notes`, `papers`, `revision`, `worksheets`.
- Every file has `view_url` (inline PDF) and `download_url` (attachment, counts a download). **These two URLs are public** – no key needed – so you can put them straight into a link, `<a download>`, an `<iframe>`/PDF viewer, or a mobile download manager. They support HTTP Range.

## Endpoints
| Method & path | Purpose |
|---|---|
| `GET /api/v1/health` | Liveness (no key) |
| `GET /api/v1/stats` | Totals, counts per material, last sync |
| `GET /api/v1/material-types` | The four types with counts |
| `GET /api/v1/folders/{id}` | Open a folder (`root` = top). Returns breadcrumbs, sub-folders, paged files. Params: `type`, `sort`, `page`, `limit` |
| `GET /api/v1/files` | Search/list files. Params: `q`, `type`, `class`, `subject`, `date` (`week`\|`month`\|`3months`\|`year`), `folder`, `sort` (`name`\|`new`\|`popular`), `page`, `limit` |
| `GET /api/v1/filters` | Dropdown options with counts: `classes`, `subjects`, `types`, `dates`. Same filter params as `/files`; each list ignores its own filter. Use it to build class/subject/type/date dropdowns |
| `GET /api/v1/files/{id}` | One item + breadcrumbs |
| `POST /api/v1/files/{id}/view` | Record a view (use when your app opens a PDF in its own reader) |
| `GET /api/v1/trending?limit=10` | Most viewed/downloaded |
| `GET /api/v1/recent?limit=10` | Newest uploads |
| `POST /api/v1/sync` | Start a Drive sync now. Needs the API key **and** `X-Admin-Token: <ADMIN_TOKEN>` |
| `GET /api/v1/sync` | Sync status/history (error details only with admin token) |

## Examples
```bash
KEY=your-key; BASE=https://notes.yourschool.in

# Browse: top-level classes, then into a folder
curl -H "X-API-Key: $KEY" $BASE/api/v1/folders/root
curl -H "X-API-Key: $KEY" "$BASE/api/v1/folders/FOLDER_ID?type=notes&limit=50"

# Search past papers about maths
curl -H "X-API-Key: $KEY" "$BASE/api/v1/files?q=maths&type=papers"

# Refresh right after a teacher uploads
curl -X POST -H "X-API-Key: $KEY" -H "X-Admin-Token: $ADMIN" $BASE/api/v1/sync
```
```js
// JavaScript / React Native
const r = await fetch(`${BASE}/api/v1/files?q=chemistry&limit=10`, { headers: { 'X-API-Key': KEY } });
const { data, meta } = await r.json();
data.forEach(f => console.log(f.title, f.material_label, f.download_url));
```
Class and subject are worked out from the Drive folder names (a folder like `Class 10`, then the next folder such as `Science`), so keep that layout.

Item shape: `id, type, name, title, parent_id, path, class, subject, material, material_label, size_bytes, modified_at, views, downloads, item_count (folders), view_url, download_url`.

## Keep the key safe
A key embedded in a public website or app can be read by anyone. For browser apps, call the portal from your own backend, or use a key that only unlocks this read-only, student-visible data. Never put `ADMIN_TOKEN` in client code.
