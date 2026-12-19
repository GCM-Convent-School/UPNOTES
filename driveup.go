package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

const driveWriteScope = "https://www.googleapis.com/auth/drive"

var driveUploadAPI = "https://www.googleapis.com/upload/drive/v3/files"

var (
	folderCacheMu sync.Mutex
	folderCache   = map[string]string{}
	classWordRe   = regexp.MustCompile(`(?i)^(class|grade|std|standard)[\s.\-]*([0-9]{1,2}|[ivx]{1,4})$`)
)

// tidy gives names a consistent look: "science" -> "Science", "evs" stays short acronyms in capitals.
func tidy(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if len(w) <= 4 && w == strings.ToUpper(w) {
			continue
		}
		r := []rune(strings.ToLower(w))
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

func normClass(s string) string {
	s = cleanText(s, 30)
	if allDigits(s) {
		return "Class " + s
	}
	if m := classWordRe.FindStringSubmatch(s); m != nil {
		return "Class " + strings.ToUpper(m[2])
	}
	return tidy(s)
}

func normSubject(s string) string { return tidy(cleanText(s, 40)) }

func qEsc(s string) string { return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) }

// driveReady reports whether uploads can go straight into the connected Google Drive folder.
func (a *App) driveReady() bool {
	return !a.cfg.Demo && a.db.getSetting("google_scope") == "rw" && a.db.getSetting("google_folder_id") != "" && a.driveClient() != nil
}

// driveFolder finds (or creates) a sub-folder called name inside parent.
func (a *App) driveFolder(ctx context.Context, c *http.Client, parent, name string) (string, error) {
	key := parent + "/" + strings.ToLower(name)
	folderCacheMu.Lock()
	id, ok := folderCache[key]
	folderCacheMu.Unlock()
	if ok {
		return id, nil
	}
	v := url.Values{"q": {fmt.Sprintf("name='%s' and '%s' in parents and mimeType='%s' and trashed=false", qEsc(name), qEsc(parent), folderMime)},
		"fields": {"files(id)"}, "pageSize": {"1"}, "supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"}}
	req, _ := http.NewRequestWithContext(ctx, "GET", driveAPI+"?"+v.Encode(), nil)
	resp, err := c.Do(req)
	if err != nil {
		return "", errors.New("could not reach Google Drive")
	}
	var found struct{ Files []struct{ ID string } }
	if resp.StatusCode != 200 {
		e := driveError(resp)
		resp.Body.Close()
		return "", e
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&found)
	resp.Body.Close()
	if len(found.Files) > 0 {
		id = found.Files[0].ID
	} else {
		meta, _ := json.Marshal(map[string]any{"name": name, "mimeType": folderMime, "parents": []string{parent}})
		req, _ := http.NewRequestWithContext(ctx, "POST", driveAPI+"?supportsAllDrives=true&fields=id", bytes.NewReader(meta))
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.Do(req)
		if err != nil {
			return "", errors.New("could not reach Google Drive")
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return "", driveError(resp)
		}
		var made struct{ ID string }
		json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&made)
		id = made.ID
	}
	if id == "" {
		return "", errors.New("Google Drive did not return a folder")
	}
	folderCacheMu.Lock()
	folderCache[key] = id
	folderCacheMu.Unlock()
	return id, nil
}

func clearFolderCache() {
	folderCacheMu.Lock()
	folderCache = map[string]string{}
	folderCacheMu.Unlock()
}

// driveCreate uploads one PDF into a Drive folder and returns its file ID.
func driveCreate(ctx context.Context, c *http.Client, parent, name string, body io.Reader) (string, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		meta, _ := json.Marshal(map[string]any{"name": name, "parents": []string{parent}, "mimeType": "application/pdf"})
		p, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}})
		p.Write(meta)
		p2, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/pdf"}})
		_, err := io.Copy(p2, body)
		if err == nil {
			err = mw.Close()
		}
		pw.CloseWithError(err)
	}()
	req, _ := http.NewRequestWithContext(ctx, "POST", driveUploadAPI+"?uploadType=multipart&supportsAllDrives=true&fields=id", pr)
	req.Header.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())
	resp, err := c.Do(req)
	if err != nil {
		return "", errors.New("could not reach Google Drive")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", driveError(resp)
	}
	var out struct{ ID string }
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	if out.ID == "" {
		return "", errors.New("Google Drive did not confirm the upload")
	}
	return out.ID, nil
}

// drivePatch changes a Drive file (rename, trash).
func drivePatch(ctx context.Context, c *http.Client, id string, fields map[string]any) error {
	b, _ := json.Marshal(fields)
	req, _ := http.NewRequestWithContext(ctx, "PATCH", driveAPI+"/"+url.PathEscape(id)+"?supportsAllDrives=true&fields=id", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return errors.New("could not reach Google Drive")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return driveError(resp)
	}
	return nil
}

func uploadName(filename, title string) string {
	name := title
	if name == "" {
		name = cleanText(strings.TrimSuffix(pathBase(filename), pathExt(filename)), 120)
	}
	if name == "" {
		name = "Untitled notes"
	}
	return name
}

func pathBase(f string) string {
	f = strings.ReplaceAll(f, "\\", "/")
	if i := strings.LastIndex(f, "/"); i >= 0 {
		f = f[i+1:]
	}
	return f
}
func pathExt(f string) string {
	f = pathBase(f)
	if i := strings.LastIndex(f, "."); i > 0 {
		return f[i:]
	}
	return ""
}

// uploadToDrive files a PDF into  <synced folder> / Class / Subject / Type [/ Chapter]  and lists it for students at once.
func (a *App) uploadToDrive(ctx context.Context, src io.Reader, size int64, filename, title, class, subject, typ, chapter string) (string, error) {
	br := bufio.NewReader(src)
	if head, err := br.Peek(5); err != nil || string(head) != "%PDF-" {
		return "", errors.New("not a PDF file")
	}
	c := a.driveClient()
	root := a.db.getSetting("google_folder_id")
	label := materialLabels[typ]
	cur := root
	segs := []string{class, subject, label}
	if chapter != "" {
		segs = append(segs, chapter) // Class / Subject / Type / Chapter
	}
	for _, seg := range segs {
		id, err := a.driveFolder(ctx, c, cur, seg)
		if err != nil {
			clearFolderCache()
			return "", err
		}
		cur = id
	}
	name := uploadName(filename, title)
	id, err := driveCreate(ctx, c, cur, name+".pdf", br)
	if err != nil {
		return "", err
	}
	path := strings.Join(segs, " / ")
	if _, err := a.db.Exec(`INSERT OR REPLACE INTO nodes(id,parent_id,name,is_folder,size,modified,material,path,class_name,subject,seen) VALUES(?,?,?,?,?,?,?,?,?,?,1)`,
		id, cur, name+".pdf", 0, size, now(), typ, path, class, subject); err != nil {
		return "", errors.New("saved to Drive, but the portal database failed; run a sync")
	}
	a.db.Exec(`INSERT OR REPLACE INTO overrides(file_id,class_name,subject,material,name) VALUES(?,?,?,?,'')`, id, class, subject, typ)
	a.db.Exec(`INSERT OR REPLACE INTO drive_uploads(file_id,created) VALUES(?,?)`, id, now())
	return id, nil
}

func (a *App) isDriveUpload(id string) bool {
	var n int
	a.db.QueryRow(`SELECT COUNT(*) FROM drive_uploads WHERE file_id=?`, id).Scan(&n)
	return n > 0
}
