package main

// Extra details about a file: exam year, difficulty and author. They live in their own table,
// keyed by file ID, so a Google Drive sync never overwrites them.

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

const metaSchema = `
CREATE TABLE IF NOT EXISTS file_meta(
  file_id TEXT PRIMARY KEY,
  year INTEGER NOT NULL DEFAULT 0,
  difficulty TEXT NOT NULL DEFAULT '',
  author TEXT NOT NULL DEFAULT ''
);`

const minYear = 1990

var difficulties = []string{"easy", "medium", "hard"}

type Meta struct {
	Year       int
	Difficulty string
	Author     string
}

// parseYear accepts "" or "0" (not set) or a sensible exam year.
func parseYear(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "0" {
		return 0, nil
	}
	y, err := strconv.Atoi(s)
	if last := time.Now().Year() + 1; err != nil || y < minYear || y > last {
		return 0, errors.New("year must be between " + strconv.Itoa(minYear) + " and " + strconv.Itoa(last))
	}
	return y, nil
}

// yearInName picks an exam year out of a file name, or 0. Only a number of exactly four digits
// counts, so set codes and long dates are not mistaken for years.
func yearInName(name string) int {
	for _, n := range strings.FieldsFunc(name, func(r rune) bool { return r < '0' || r > '9' }) {
		if len(n) != 4 {
			continue
		}
		if y, err := parseYear(n); err == nil && y != 0 {
			return y
		}
	}
	return 0
}

// fillPaperYears gives past papers that have no year the one in their file name.
// A year that is already set is never changed.
func (d *DB) fillPaperYears() error {
	rows, err := d.Query(`SELECT id,name FROM nodes WHERE is_folder=0 AND material='papers'
 AND id NOT IN (SELECT file_id FROM file_meta WHERE year>0)`)
	if err != nil {
		return err
	}
	years := map[string]int{}
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			if y := yearInName(name); y != 0 {
				years[id] = y
			}
		}
	}
	rows.Close()
	for id, y := range years {
		if _, err := d.Exec(`INSERT INTO file_meta(file_id,year) VALUES(?,?)
 ON CONFLICT(file_id) DO UPDATE SET year=excluded.year WHERE file_meta.year=0`, id, y); err != nil {
			return err
		}
	}
	return rows.Err()
}

func parseDifficulty(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", nil
	}
	for _, d := range difficulties {
		if s == d {
			return s, nil
		}
	}
	return "", errors.New("difficulty must be easy, medium or hard")
}

func cleanAuthor(s string) string { return cleanText(strings.Join(strings.Fields(s), " "), 80) }

func (d *DB) getMeta(id string) Meta {
	var m Meta
	d.QueryRow(`SELECT year,difficulty,author FROM file_meta WHERE file_id=?`, id).Scan(&m.Year, &m.Difficulty, &m.Author)
	return m
}

func (d *DB) setMeta(id string, m Meta) error {
	if m == (Meta{}) {
		_, err := d.Exec(`DELETE FROM file_meta WHERE file_id=?`, id)
		return err
	}
	_, err := d.Exec(`INSERT INTO file_meta(file_id,year,difficulty,author) VALUES(?,?,?,?)
 ON CONFLICT(file_id) DO UPDATE SET year=excluded.year,difficulty=excluded.difficulty,author=excluded.author`,
		id, m.Year, m.Difficulty, m.Author)
	return err
}
