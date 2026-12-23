package main

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestChapterNames(t *testing.T) {
	for in, want := range map[string]string{"ch 3": "Chapter 3", "CHAPTER-04": "Chapter 4", "unit 2": "Unit 2", "Light / Reflection": "Light - Reflection", "  Real Numbers ": "Real Numbers", "": ""} {
		if got := normChapter(in); got != want {
			t.Errorf("normChapter(%q)=%q want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"Class 10 Science Chapter 3 Notes.pdf": "Chapter 3", "maths_ch-12_formulae.pdf": "Chapter 12", "Class 9 Unit 2 worksheet.pdf": "Unit 2", "Class 9 Maths.pdf": "", "Class 9 Maths ch.pdf": ""} {
		if got := detectChapter(in, ""); got != want {
			t.Errorf("detectChapter(%q)=%q want %q", in, got, want)
		}
	}
}

func TestChapterUpload(t *testing.T) {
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

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "Class 10 Science Chapter 3 Light.pdf") // chapter comes from the name
	fw.Write([]byte("%PDF-1.4\nx\n%%EOF"))
	fw2, _ := mw.CreateFormFile("file", "extra.pdf") // no chapter in the name; none chosen
	fw2.Write([]byte("%PDF-1.4\ny\n%%EOF"))
	mw.WriteField("class", "10")
	mw.WriteField("subject", "Science")
	mw.WriteField("type", "notes")
	mw.Close()
	req := httptest.NewRequest("POST", "/api/admin/uploads", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Admin-Token", "tok")
	rec := httptest.NewRecorder()
	a.adminUpload(rec, req)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), "Class 10 › Science › Class Notes › Chapter 3") {
		t.Fatalf("upload failed: %d %s", rec.Code, rec.Body.String())
	}
	// the chain Class 10 / Science / Class Notes / Chapter 3 exists, and the second file sits one level up
	byName := map[string]string{}
	for id, f := range md.files {
		byName[f["name"].(string)] = id
	}
	chain := []string{}
	for p := md.files[byName["Class 10 Science Chapter 3 Light.pdf"]]["parent"].(string); p != "ROOT"; p = md.files[p]["parent"].(string) {
		chain = append([]string{md.files[p]["name"].(string)}, chain...)
	}
	if strings.Join(chain, "/") != "Class 10/Science/Class Notes/Chapter 3" {
		t.Fatalf("wrong folders: %v", chain)
	}
	if p := md.files[byName["extra.pdf"]]["parent"].(string); md.files[p]["name"] != "Class Notes" {
		t.Fatalf("chapter-less file should sit in Class Notes, got %v", md.files[p]["name"])
	}

	// the chapter now appears as a suggestion, and admins can add chapters in advance
	post := func(b string) int {
		r := httptest.NewRequest("POST", "/api/admin/catalog", bytes.NewReader([]byte(b)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Admin-Token", "tok")
		w := httptest.NewRecorder()
		a.adminCatalogAdd(w, r)
		return w.Code
	}
	if c := post(`{"class":"10","subject":"Science","chapter":"ch 4"}`); c != 201 {
		t.Fatalf("add chapter: %d", c)
	}
	if c := post(`{"class":"10","chapter":"Chapter 9"}`); c != 400 {
		t.Fatalf("chapter without subject accepted: %d", c)
	}
	g := httptest.NewRecorder()
	gr := httptest.NewRequest("GET", "/api/admin/catalog", nil)
	gr.Header.Set("X-Admin-Token", "tok")
	a.adminCatalog(g, gr)
	if !strings.Contains(g.Body.String(), `"Class 10|Science":["Chapter 3","Chapter 4"]`) {
		t.Fatalf("chapters missing: %s", g.Body.String())
	}
}
