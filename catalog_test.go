package main

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogAdd(t *testing.T) {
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

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/admin/catalog", bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Admin-Token", "tok")
		rec := httptest.NewRecorder()
		a.adminCatalogAdd(rec, req)
		return rec
	}
	if rec := post(`{"class":"7","subject":"science"}`); rec.Code != 201 || !strings.Contains(rec.Body.String(), `"drive":true`) {
		t.Fatalf("add failed: %d %s", rec.Code, rec.Body.String())
	}
	names := map[string]bool{}
	for _, f := range md.files {
		names[f["name"].(string)] = true
	}
	if !names["Class 7"] || !names["Science"] {
		t.Fatalf("Drive folders missing: %v", names)
	}
	if rec := post(`{"class":""}`); rec.Code != 400 {
		t.Fatalf("empty class accepted: %d", rec.Code)
	}
	req := httptest.NewRequest("GET", "/api/admin/catalog", nil)
	req.Header.Set("X-Admin-Token", "tok")
	rec := httptest.NewRecorder()
	a.adminCatalog(rec, req)
	if !strings.Contains(rec.Body.String(), `"Class 7"`) || !strings.Contains(rec.Body.String(), `"Science"`) {
		t.Fatalf("catalog missing entries: %s", rec.Body.String())
	}
}
