package main

// Extra details about a file: exam year, difficulty and author. They live in their own table,
// keyed by file ID, so a Google Drive sync never overwrites them.

import (
	"errors"
	"regexp"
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

var yearRe = regexp.MustCompile(`(?:19|20)[0-9]{2}`)

// yearInName picks an exam year out of a file name, or 0.
func yearInName(name string) int {
	for _, m := range yearRe.FindAllString(name, -1) {
		if y, err := parseYear(m); err == nil && y != 0 {
			return y
		}
	}
	return 0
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
