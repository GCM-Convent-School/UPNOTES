# GCM Convent School, Dirba – Study Material & Notes Portal

Teachers drop PDFs into a Google Drive folder (e.g. `Class 10 / Science / Chapter 1`).
The portal copies the folder structure into a local SQLite database every 15 minutes and shows it
as a fast file explorer. **Students never see Google Drive, Drive links or a Google login.**
PDFs are fetched by the server (read-only) and served from the school's own website.

## Features
- Folder explorer with breadcrumbs, grid / list view, instant search across all notes
- Automatic material type (Class Notes, Past Papers, Revision Summaries, Worksheets) from file/folder names, with filter chips
- Trending notes (most viewed + downloaded) and Recently added
- Full-screen in-app PDF reader (PDF.js, bundled – works offline from the server)
- One-click download on every card and in the reader; download and view counts stored in SQLite
- Saved Study List (stars) kept in the student's browser – no account needed
- Admin page `/admin` with a protected **Sync now** button and sync history
- Single Go binary, pure-Go SQLite (no CGO), read-only Drive access

## Naming tips for teachers (type detection)
A file is tagged automatically if its name or folder path contains: `past paper`, `sample paper`, `board paper`, `question paper` → **Past Papers**;
`worksheet`, `assignment`, `practice` → **Worksheets**; `revision`, `summary`, `formula`, `cheat sheet` → **Revision Summaries**; anything else → **Class Notes**.
Only PDF files and folders are shown.

## 1. Connect Google Drive (one time)
1. Go to <https://console.cloud.google.com/> and create a project (e.g. "GCM Study Portal").
2. **APIs & Services → Library** → search **Google Drive API** → **Enable**.
3. **APIs & Services → Credentials → Create credentials → Service account**. Name it `study-portal`, click through (no roles needed).
4. Open the new service account → **Keys → Add key → Create new key → JSON**. A file downloads – rename it `credentials.json` and put it next to the portal program. Keep it private.
5. Copy the service account's email address (looks like `study-portal@your-project.iam.gserviceaccount.com`).
6. In Google Drive, open the school's study-material folder → **Share** → paste that email → role **Viewer** → Send. (Viewer = read-only; the portal can never change or delete files.)
7. Open that folder in Drive. The URL looks like `https://drive.google.com/drive/folders/1AbC...xyz` – the part after `/folders/` is the **folder ID**.
8. Copy `.env.example` to `.env` and set `DRIVE_FOLDER_ID`, `ADMIN_TOKEN` (a long random password) and keep `GOOGLE_SERVICE_ACCOUNT_FILE=credentials.json`.

Teachers only need access to the shared Drive folder (Editor) to upload; they never touch the portal.

## 2. Run
```bash
go build -o portal .          # or: GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o portal .
./portal
```
Open <http://localhost:8080>. The first sync starts immediately, then every 15 minutes
(`SYNC_INTERVAL_MINUTES`). Data lives in `data/` (database + PDF cache) – back that folder up if you like; it can be rebuilt from Drive at any time.

Try it without Drive first: `DEMO_MODE=1 ./portal` loads sample classes and notes.

## 3. Refresh right after an upload
Open `/admin`, enter the `ADMIN_TOKEN`, click **Sync now**. Or from a terminal:
```bash
curl -X POST -H "X-Admin-Token: YOUR_TOKEN" https://your-site/api/admin/sync
```

## 4. Put it on the internet
Run the binary on a small server/VPS (a systemd service works well) behind HTTPS – e.g. Caddy:
```
notes.yourschool.in {
    reverse_proxy localhost:8080
}
```
Use HTTPS, otherwise the admin token travels unencrypted.

To keep it running after reboots on a Linux server, use the ready-made service file [deploy/gcm-portal.service](deploy/gcm-portal.service) (install steps are in its header comments).

## API for other applications
A versioned REST API lives at `/api/v1` (API-key auth, CORS, paging, rate limiting, OpenAPI spec at `/api/v1/openapi.json`, browsable docs at `/api/docs`). See [API.md](API.md).

## Configuration (.env or environment)
| Variable | Default | Meaning |
|---|---|---|
| `DRIVE_FOLDER_ID` | – | ID of the shared Drive root folder |
| `GOOGLE_SERVICE_ACCOUNT_FILE` | `credentials.json` | Service account key |
| `ADMIN_TOKEN` | random each start | Password for `/admin` and the sync endpoint |
| `PORT` | `8080` | HTTP port |
| `SYNC_INTERVAL_MINUTES` | `15` | Automatic sync interval |
| `DB_PATH` / `CACHE_DIR` | `data/portal.db` / `data/cache` | Storage |
| `DEMO_MODE` | `0` | `1` = sample library, no Drive |
| `API_KEYS` | empty | Keys for `/api/v1` (empty = open read-only) |
| `CORS_ORIGINS` | empty | Browser origins allowed to call the API (`*` = any) |
| `PUBLIC_BASE_URL` | from request | Base for PDF links returned by the API |
| `RATE_LIMIT_PER_MINUTE` | `120` | Per key / IP |
| `TRUST_PROXY` | `0` | `1` behind a reverse proxy |

## Notes
- Renamed/moved/deleted Drive files update on the next sync; view and download counts are kept. Deleted files disappear from the portal.
- Moving a file to a different Drive folder keeps its counts (counts follow the Drive file ID).
- A failed sync never wipes the library: the old data stays until a sync fully succeeds.
