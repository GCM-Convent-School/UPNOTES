package main

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoteTypes(t *testing.T) {
	clearFolderCache()
	t.Cleanup(clearFolderCache)
	md := &mockDrive{files: map[string]map[string]any{}}
	srv := httptest.NewServer(md.handler())
	defer srv.Close()
	driveAPI, driveUploadAPI = srv.URL+"/drive/v3/files", srv.URL+"/upload/drive/v3/files"
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{cfg: Config{UploadDir: dir, AdminToken: "tok"}, db: db, syncer: &Syncer{db: db}, cache: &Cache{dir: dir}, limits: newLimiter(100), authLimits: newLimiter(100)}
	a.g.client = srv.Client()
	db.setSetting("google_scope", "rw")
	db.setSetting("google_folder_id", "ROOT")
	db.setSetting("google_refresh", "x")

	do := func(method, path, key, body string, h func(http.ResponseWriter, *http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Admin-Token", "tok")
		if key != "" {
			req.SetPathValue("key", key)
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}
	if got := len(typeList()); got != 4 {
		t.Fatalf("expected 4 built-in types, got %d", got)
	}
	// add a type
	rec := do("POST", "/api/admin/types", "", `{"label":"  Chapterwise   Notes "}`, a.adminAddType)
	if rec.Code != 201 || typeLabel("c-chapterwise-notes") != "Chapterwise Notes" {
		t.Fatalf("add failed: %d %s", rec.Code, rec.Body.String())
	}
	for _, bad := range []string{`{"label":"chapterwise notes"}`, `{"label":"Class Notes"}`, `{"label":"ab"}`, `{"label":""}`} {
		if rec := do("POST", "/api/admin/types", "", bad, a.adminAddType); rec.Code != 400 {
			t.Errorf("%s accepted: %d", bad, rec.Code)
		}
	}
	// slashes can't create sub-folders
	do("POST", "/api/admin/types", "", `{"label":"Unit/Test Papers"}`, a.adminAddType)
	if typeLabel("c-unit-test-papers") != "Unit-Test Papers" {
		t.Errorf("slash not cleaned: %v", typeList())
	}
	// rename a built-in; it survives a reload from the database
	if rec := do("PUT", "/api/admin/types/papers", "papers", `{"label":"Question Papers"}`, a.adminRenameType); rec.Code != 200 {
		t.Fatalf("rename failed: %d %s", rec.Code, rec.Body.String())
	}
	db.loadTypes()
	if typeLabel("papers") != "Question Papers" || typeLabel("c-chapterwise-notes") == "" {
		t.Fatalf("types not persisted: %v", typeList())
	}
	// files named after a type are recognised
	if k := detectMaterial("x.pdf", "Class 10 / Science / Chapterwise Notes / Chapter 2"); k != "c-chapterwise-notes" {
		t.Errorf("custom type not detected: %q", k)
	}
	if k := detectMaterial("x.pdf", "Class 10 / Science / Question Papers"); k != "papers" {
		t.Errorf("renamed built-in not detected: %q", k)
	}
	// upload with the custom type: folder named after it, listed under it
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "Class 9 Maths Chapter 1.pdf")
	fw.Write([]byte("%PDF-1.4\nx\n%%EOF"))
	mw.WriteField("type", "c-chapterwise-notes")
	mw.Close()
	req := httptest.NewRequest("POST", "/api/admin/uploads", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Admin-Token", "tok")
	up := httptest.NewRecorder()
	a.adminUpload(up, req)
	if up.Code != 201 || !strings.Contains(up.Body.String(), "Class 9 › Mathematics › Chapterwise Notes › Chapter 1") {
		t.Fatalf("upload failed: %d %s", up.Code, up.Body.String())
	}
	var mat string
	db.QueryRow(`SELECT material FROM nodes WHERE name='Class 9 Maths Chapter 1.pdf'`).Scan(&mat)
	if mat != "c-chapterwise-notes" {
		t.Fatalf("file type = %q", mat)
	}
	// built-ins can't be deleted; custom ones can, and their files go back to Class Notes
	if rec := do("DELETE", "/api/admin/types/notes", "notes", ``, a.adminDeleteType); rec.Code != 400 {
		t.Errorf("built-in deleted: %d", rec.Code)
	}
	if rec := do("DELETE", "/api/admin/types/c-chapterwise-notes", "c-chapterwise-notes", ``, a.adminDeleteType); rec.Code != 200 {
		t.Fatalf("delete failed: %d %s", rec.Code, rec.Body.String())
	}
	db.QueryRow(`SELECT material FROM nodes WHERE name='Class 9 Maths Chapter 1.pdf'`).Scan(&mat)
	if mat != "notes" || typeLabel("c-chapterwise-notes") != "" {
		t.Fatalf("after delete: material=%q labels=%v", mat, typeList())
	}
	// no login, no changes
	req = httptest.NewRequest("POST", "/api/admin/types", bytes.NewReader([]byte(`{"label":"Hacked"}`)))
	anon := httptest.NewRecorder()
	a.adminAddType(anon, req)
	if anon.Code != 401 {
		t.Errorf("anonymous add: %d", anon.Code)
	}
}
