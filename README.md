# GCM Convent School, Dirba – Study Material & Notes Portal

Teachers drop PDFs into a Google Drive folder (e.g. `Class 10 / Science / Chapter 1`).
The portal copies the folder structure into a local SQLite database every 15 minutes and shows it
as a fast file explorer. **Students never see Google Drive, Drive links or a Google login.**
PDFs are fetched by the server (read-only) and served from the school's own website.

## Features
- Dashboard-style layout with a **left menu**, three coloured **dropdown buttons** (Class, Subject, Type) plus a Date dropdown, and **reading progress bars** (per document, overall and "Continue reading"), a **notice board** for teacher announcements, and optional **student accounts** — progress is saved on the server per login, so it follows the student to any device. Reading and downloading never require an account. Folders are never shown to students — only files
- Home page with **dropdown filters** (Class, Subject, Type, Date added) plus search and sort; the filters live in the web address, so any view can be shared or bookmarked
- Folder explorer (📁 Folders) with breadcrumbs, grid / list view; each file links back to its folder
- Automatic material type (Class Notes, Past Papers, Revision Summaries, Worksheets) from file/folder names, with filter chips
- Trending notes (most viewed + downloaded) and Recently added
- Full-screen in-app PDF reader (PDF.js, bundled – works offline from the server)
- One-click download on every card and in the reader; download and view counts stored in SQLite
- Saved Study List (stars) kept in the student's browser – no account needed
- Admin page `/admin` with a protected **Sync now** button and sync history
- Single Go binary, pure-Go SQLite (no CGO), read-only Drive access

## Folder layout (class & subject detection)
Class and subject come from the Drive folder names: a folder named like `Class 10` / `Grade 9` / `Nursery` is the class, and the next folder that isn't a chapter or material type (e.g. `Science`) is the subject. Example: `Class 10 / Science / Chapter 1 / Notes.pdf`. Files in `Past Papers` folders get their subject from a subject name in the file name (e.g. `Science Sample Paper 2024.pdf`).

## Naming tips for teachers (type detection)
A file is tagged automatically if its name or folder path contains: `past paper`, `sample paper`, `board paper`, `question paper` → **Past Papers**;
`worksheet`, `assignment`, `practice` → **Worksheets**; `revision`, `summary`, `formula`, `cheat sheet` → **Revision Summaries**; anything else → **Class Notes**. `question bank` / `q bank` → **Question Bank**.

Each file can also carry a **year** (asked for every past paper), an optional **difficulty** (Easy, Medium, Hard) and an optional **author**. Set them when uploading or in *Library*; they survive Drive syncs. A past paper with no year gets the one in its file name (after each sync and at startup); a year you set is never changed.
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
A versioned REST API lives at `/api/v1` (read or read & write tokens generated in `/admin` → *API tokens*, CORS, paging, rate limiting, OpenAPI spec at `/api/v1/openapi.json`, browsable docs at `/api/docs`). See [API.md](API.md).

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
| `API_KEYS` | empty | Extra read-only keys for `/api/v1` (tokens are normally made in `/admin`) |
| `CORS_ORIGINS` | empty | Browser origins allowed to call the API (`*` = any) |
| `PUBLIC_BASE_URL` | from request | Base for PDF links returned by the API |
| `RATE_LIMIT_PER_MINUTE` | `120` | Per key / IP |
| `TRUST_PROXY` | `0` | `1` behind a reverse proxy |

## Two-way sync with Google Drive
With a Drive account connected **with edit access** (the Gmail connection below), the portal and Drive stay in step:

| Done in… | Result |
|---|---|
| Drive: add, rename, move or delete a file | The portal follows at the next sync. Moving a file to another folder sets its class, subject and type from the new folder. |
| Portal: upload | Saved to `Class / Subject / Type [/ Chapter]` in Drive. |
| Portal: change class, subject or type | The Drive file moves to the matching folder. |
| Portal: rename or delete | Renamed in Drive, or moved to the Drive trash. |
| Portal uploads made before edit access | Copied into Drive by the next sync. Old links keep working; the copy on the server stays as a backup. |

With a read-only connection (service account as *Viewer*) changes only flow from Drive to the portal.

## Notes
- Renamed/moved/deleted Drive files update on the next sync; view and download counts are kept. Deleted files disappear from the portal.
- Moving a file to a different Drive folder keeps its counts (counts follow the Drive file ID).
- A failed sync never wipes the library: the old data stays until a sync fully succeeds.


## Student accounts, progress and notice board

- **Students** sign up themselves (name, username, password) from the *Sign in* button. Passwords are stored as salted PBKDF2 hashes; sessions use an HttpOnly cookie that lasts 30 days. Logins and sign-ups are rate limited.
- **Progress** (page reached, finished or not) is saved per account as the student reads. Guests can read everything; they just do not get progress tracking. The *Saved list* still stays on the device.
- **Notice board:** open `/admin`, sign in with the admin token, and use *Notice board* to post, pin or delete announcements (optional "hide after" date). Notices show on every dashboard and on the *Notice board* page. Public API: `GET /api/v1/notices`.
- **Students (admin):** the same page lists accounts, lets you reset a forgotten password (a new random one is shown once) or delete an account.
- Serve the site over HTTPS in production (set `TRUST_PROXY=1` behind a proxy that sends `X-Forwarded-Proto`) so the session cookie is marked `Secure`.

## Admin login, notices and note uploads

- Open `/admin`. Sign in with an **admin account** (username *or* mobile number + password), or with the main **admin token** from `.env`.
- Admin accounts can **write notices**, **upload notes** (PDF, up to 25 MB each, several at once; choose class, subject and type), manage students and trigger a Drive sync. Uploaded notes show up for students immediately and are never removed by the Google Drive sync (with edit access they are copied into Drive). Files are stored in `data/uploads` (change with `UPLOAD_DIR`).
- Only the main admin token can add or remove admin (teacher) accounts (*Teachers* section). You can also create the first admin account from `.env`:
  `ADMIN_USERNAME`, `ADMIN_PASSWORD`, optional `ADMIN_PHONE` and `ADMIN_NAME` (created once, at startup, if the username does not exist).
- Student accounts can never sign in as admin; admin rights are only set by the token holder or by `.env`.

## Connect Google Drive with a Gmail account (no JSON key needed)

As an alternative to the service-account file, an admin can link Drive from the browser:

1. **One-time Google setup:** in [Google Cloud Console](https://console.cloud.google.com/) create a project, enable the **Google Drive API**, configure the **OAuth consent screen** (External; add the teacher's Gmail as a *test user*), then create an **OAuth client ID → Web application**. Add the redirect URI shown in `/admin` → *Drive sync* (for local use: `http://localhost:8080/api/admin/google/callback`; behind a domain set `PUBLIC_BASE_URL` and use `https://your-domain/api/admin/google/callback`).
2. Put the client ID and secret in `.env` as `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`, restart.
3. In `/admin` → **Drive sync**, type the Gmail address, press **Connect Google Drive**, sign in with that Gmail and approve *read-only* access. The portal checks that the signed-in account matches the address you typed.
4. Pick the notes folder from the list (My Drive / Shared with me) or paste its link. Syncing starts straight away and then every 15 minutes.

Notes: access is `drive.readonly`. The long-term Google token is kept in the portal's database (`data/portal.db`), so keep that file private and back it up carefully. *Disconnect* revokes it. A connected account takes priority over `credentials.json`; `DEMO_MODE=1` still uses the sample library.

## Uploading notes, assigning class, renaming

- **Upload notes (`/admin`):** choose PDFs, the class, subject and type. When Google Drive is connected (with a folder chosen), each file is saved **into your Drive folder** as `Class › Subject › Type` (folders are created automatically) and students see it straight away. The next sync picks up the same file, so nothing is duplicated. Without a Drive connection the file is kept in the portal (`data/uploads`).
- **Permission:** saving into Drive needs read-and-write access to the connected Google account. If you connected earlier with read-only access, the *Google Drive* section shows **Reconnect Google** — approve the new permission once. Deleting an uploaded file moves it to the **Drive trash** (recoverable).
- **Library:** every file (from Drive or uploaded), 50 a page, with search and filters. Open one to edit it, or tick several to change or delete them together. Deleting moves the Drive copy to the Drive trash. Renaming also renames the file in Google Drive when write access is on (otherwise the new name is kept in the portal). All choices are kept on every future sync. Class and subject are tidied automatically (`class 10` → `Class 10`, `science` → `Science`).

## Admin sign-in (mobile OTP)

Admins sign in at `/admin` with their **registered mobile number** and a one-time code. Only numbers saved on an admin account work, and an unknown number gets the same reply as a known one. Codes last 5 minutes, work once, die after 5 wrong tries, and a new one can be requested every 30 seconds. Admin accounts can no longer sign in with a password; the `ADMIN_TOKEN` option stays for the server owner.

**Dummy mode (current):** no SMS service is connected, so nothing is texted. The code is `ADMIN_DUMMY_OTP` from `.env`, or a random 6-digit code created once and kept in the database (`settings` → `admin_dummy_otp`). Anyone who knows that code and an admin's number can sign in, so keep it private and connect a real SMS service before the portal is used publicly.

**Email + password admins:** an admin account that has an email saved (Teachers section, or `ADMIN_EMAIL` with `ADMIN_USERNAME`/`ADMIN_PASSWORD` at first start) can also sign in at `/admin` with *Email & password*. Accounts with only a mobile number use the OTP. Only admin accounts work at `/admin`; student accounts cannot. The Teachers section (add or remove admins) needs the server `ADMIN_TOKEN`.
