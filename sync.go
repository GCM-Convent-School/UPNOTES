package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Syncer struct {
	db      *DB
	src     Source
	cache   *Cache
	running sync.Mutex
	state   sync.Mutex
	active  bool
}

var errNoSource = errors.New("Google Drive is not configured (see README: set DRIVE_FOLDER_ID and add credentials.json)")

func (s *Syncer) Running() bool {
	s.state.Lock()
	defer s.state.Unlock()
	return s.active
}

// Start launches a background sync unless one is already running.
func (s *Syncer) Start(trigger string) bool {
	if !s.running.TryLock() {
		return false
	}
	s.state.Lock()
	s.active = true
	s.state.Unlock()
	go func() {
		defer func() {
			s.state.Lock()
			s.active = false
			s.state.Unlock()
			s.running.Unlock()
		}()
		s.run(trigger)
	}()
	return true
}

func (s *Syncer) run(trigger string) {
	l := SyncLog{Started: now(), Trigger: trigger}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	files, folders, err := s.walk(ctx)
	l.Finished = now()
	if err != nil {
		l.Status, l.Message = "error", err.Error()
		log.Printf("sync (%s) failed: %v", trigger, err)
	} else {
		l.Status, l.Files, l.Folders = "ok", files, folders
		l.Message = fmt.Sprintf("%d files, %d folders", files, folders)
		log.Printf("sync (%s) ok: %s", trigger, l.Message)
		s.cache.Prune(s.db.allFileIDs())
	}
	s.db.logSync(l)
}

type walkItem struct{ id, parent, path string }

func (s *Syncer) walk(ctx context.Context) (files, folders int, err error) {
	if s.src == nil {
		return 0, 0, errNoSource
	}
	var nodes []Node
	seen := map[string]bool{s.src.RootID(): true}
	queue := []walkItem{{s.src.RootID(), "root", ""}}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		items, err := s.src.List(ctx, it.id)
		if err != nil {
			return 0, 0, err
		}
		for _, r := range items {
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			name := cleanName(r.Name)
			n := Node{ID: r.ID, ParentID: it.parent, Name: name, IsFolder: r.IsFolder, Size: r.Size, Modified: r.Modified, Path: it.path}
			if r.IsFolder {
				folders++
				child := name
				if it.path != "" {
					child = it.path + " / " + name
				}
				queue = append(queue, walkItem{r.ID, r.ID, child})
			} else {
				files++
				n.Material = detectMaterial(name, it.path)
			}
			nodes = append(nodes, n)
			if len(nodes) > 300000 {
				return 0, 0, errors.New("library too large")
			}
		}
	}
	return files, folders, s.db.applySync(nodes)
}

// Cache keeps downloaded PDFs on disk so students never hit Google Drive directly.
type Cache struct {
	dir   string
	src   Source
	locks sync.Map
}

func (c *Cache) lock(id string) *sync.Mutex {
	m, _ := c.locks.LoadOrStore(id, &sync.Mutex{})
	return m.(*sync.Mutex)
}

func cacheKey(n Node) string {
	h := sha1.Sum([]byte(fmt.Sprintf("%s|%d", n.Modified, n.Size)))
	return n.ID + "." + hex.EncodeToString(h[:4]) + ".pdf"
}

func (c *Cache) Path(ctx context.Context, n Node) (string, error) {
	if c.src == nil {
		return "", errNoSource
	}
	p := filepath.Join(c.dir, cacheKey(n))
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	m := c.lock(n.ID)
	m.Lock()
	defer m.Unlock()
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	tmp, err := os.CreateTemp(c.dir, n.ID+".*.part")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if err := c.src.Fetch(ctx, n.ID, tmp); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if !validPDF(tmp.Name()) {
		return "", errors.New("downloaded file is not a valid PDF")
	}
	old, _ := filepath.Glob(filepath.Join(c.dir, n.ID+".*.pdf"))
	for _, o := range old {
		os.Remove(o)
	}
	return p, os.Rename(tmp.Name(), p)
}

func validPDF(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 1024)
	n, _ := io.ReadFull(f, b)
	return strings.Contains(string(b[:n]), "%PDF-")
}

// Prune removes cached files whose source file no longer exists.
func (c *Cache) Prune(valid map[string]bool) {
	entries, _ := os.ReadDir(c.dir)
	for _, e := range entries {
		id, _, ok := strings.Cut(e.Name(), ".")
		if ok && !valid[id] {
			os.Remove(filepath.Join(c.dir, e.Name()))
		}
	}
}
