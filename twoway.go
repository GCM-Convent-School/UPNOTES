package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// The other half of the sync: what was done in the portal is written back to Google Drive.

// driveMove moves a file between two Drive folders.
func driveMove(ctx context.Context, c *http.Client, id, from, to string) error {
	q := url.Values{"addParents": {to}, "removeParents": {from}, "supportsAllDrives": {"true"}, "fields": {"id"}}
	req, _ := http.NewRequestWithContext(ctx, "PATCH", driveAPI+"/"+url.PathEscape(id)+"?"+q.Encode(), strings.NewReader("{}"))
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

// refile moves a Drive file into Class / Subject / Type [/ Chapter] after an admin re-assigned it,
// so the folder in Drive says the same thing as the portal. n is the file as it was before.
func (a *App) refile(ctx context.Context, n Node, class, subject, typ string) error {
	if !a.driveReady() {
		return errors.New("Google Drive is not connected with edit access")
	}
	label := typeLabel(typ)
	if class == "" || subject == "" || label == "" {
		return errors.New("class, subject and type are all needed")
	}
	segs := []string{class, subject, label}
	// a file that sits in a chapter folder keeps its chapter
	if old := strings.Split(n.Path, " / "); len(old) == 4 && old[2] == typeLabel(n.Material) {
		segs = append(segs, old[3])
	}
	c := a.driveClient()
	root := a.db.getSetting("google_folder_id")
	cur := root
	for _, seg := range segs {
		id, err := a.driveFolder(ctx, c, cur, seg)
		if err != nil {
			clearFolderCache()
			return err
		}
		cur = id
	}
	from := n.ParentID
	if from == "root" {
		from = root
	}
	if cur == from {
		return nil
	}
	if err := driveMove(ctx, c, n.ID, from, cur); err != nil {
		return err
	}
	_, err := a.db.Exec(`UPDATE nodes SET parent_id=?,path=? WHERE id=?`, cur, strings.Join(segs, " / "), n.ID)
	return err
}

// pushLocalUploads copies files that only exist on this server (uploaded before Drive had edit
// access) into Google Drive. Views, progress and old links follow the file to its new ID.
// The copy on this server is left in place as a backup.
func (a *App) pushLocalUploads(ctx context.Context) {
	if !a.driveReady() {
		return
	}
	rows, err := a.db.Query(`SELECT `+nodeCols+` FROM nodes n WHERE substr(n.id,1,4)=?`, uploadPrefix)
	if err != nil {
		return
	}
	var local []Node
	for rows.Next() {
		if n, err := scanNode(rows); err == nil {
			local = append(local, n)
		}
	}
	rows.Close()
	for _, n := range local {
		if ctx.Err() != nil {
			return
		}
		if err := a.pushOne(ctx, n); err != nil {
			log.Printf("sync: could not copy %q to Drive: %v", n.Name, err)
		}
	}
}

func (a *App) pushOne(ctx context.Context, n Node) error {
	f, err := os.Open(a.uploadPath(n.ID))
	if err != nil {
		return err
	}
	defer f.Close()
	class, subject, typ := n.Class, n.Subject, n.Material
	if class == "" {
		class = unsortedClass
	}
	if subject == "" {
		subject = unsortedSubject
	}
	if typeLabel(typ) == "" {
		typ = "notes"
	}
	chapter := ""
	if p := strings.Split(n.Path, " / "); len(p) == 4 && p[0] == "Uploaded" {
		chapter = p[3]
	}
	title := strings.TrimSuffix(n.Name, ".pdf")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	id, err := a.uploadToDrive(ctx, f, n.Size, n.Name, title, class, subject, typ, chapter)
	if err != nil {
		return err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE nodes SET views=?,downloads=? WHERE id=?`, []any{n.Views, n.Downloads, id}},
		{`UPDATE OR REPLACE progress SET file_id=? WHERE file_id=?`, []any{id, n.ID}},
		{`UPDATE OR REPLACE file_meta SET file_id=? WHERE file_id=?`, []any{id, n.ID}},
		{`DELETE FROM overrides WHERE file_id=?`, []any{n.ID}},
		{`DELETE FROM nodes WHERE id=?`, []any{n.ID}},
		{`INSERT OR REPLACE INTO id_alias(old_id,new_id) VALUES(?,?)`, []any{n.ID, id}},
	} {
		if _, err := tx.Exec(q.sql, q.args...); err != nil {
			return err
		}
	}
	log.Printf("sync: copied %q to Google Drive", n.Name)
	return tx.Commit()
}

// resolveID follows a file that has moved to a new ID (see pushLocalUploads).
func (d *DB) resolveID(id string) string {
	var to string
	if d.QueryRow(`SELECT new_id FROM id_alias WHERE old_id=?`, id).Scan(&to) == nil && to != "" {
		return to
	}
	return id
}
