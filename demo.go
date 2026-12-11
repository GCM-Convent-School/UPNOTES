package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// demoSource serves a built-in sample library so the portal can be tried without Google Drive.
type demoSource struct {
	children map[string][]Remote
	meta     map[string]Remote
	n        int
}

func newDemoSource() *demoSource {
	d := &demoSource{children: map[string][]Remote{}, meta: map[string]Remote{}}
	base := time.Now().UTC().Add(-60 * 24 * time.Hour)
	folder := func(parent, name string) string {
		d.n++
		id := fmt.Sprintf("demo%d", d.n)
		r := Remote{ID: id, Name: name, IsFolder: true}
		d.children[parent] = append(d.children[parent], r)
		d.meta[id] = r
		return id
	}
	file := func(parent, name string, pages int) {
		d.n++
		id := fmt.Sprintf("demo%d", d.n)
		r := Remote{ID: id, Name: name, Size: int64(1200 + pages*420), Modified: base.Add(time.Duration(d.n) * 19 * time.Hour).Format(time.RFC3339)}
		d.children[parent] = append(d.children[parent], r)
		d.meta[id] = r
	}
	chapter := func(parent, name string, extra ...string) {
		c := folder(parent, name)
		short := strings.SplitN(name, " - ", 2)
		topic := short[len(short)-1]
		file(c, "Class Notes - "+topic+".pdf", 6)
		file(c, "Revision Summary - "+topic+".pdf", 2)
		file(c, "Worksheet - "+topic+".pdf", 3)
		for _, e := range extra {
			file(c, e, 4)
		}
	}
	for _, cls := range []string{"Class 9", "Class 10", "Class 11", "Class 12"} {
		folder("root", cls)
	}
	id := func(name string) string {
		for _, r := range d.children["root"] {
			if r.Name == name {
				return r.ID
			}
		}
		return ""
	}
	c10 := id("Class 10")
	sci := folder(c10, "Science")
	chapter(sci, "Chapter 1 - Chemical Reactions and Equations")
	chapter(sci, "Chapter 2 - Acids, Bases and Salts", "Past Paper - Acids Bases Salts 2023.pdf")
	chapter(sci, "Chapter 10 - Light Reflection and Refraction")
	maths := folder(c10, "Mathematics")
	chapter(maths, "Chapter 1 - Real Numbers")
	chapter(maths, "Chapter 2 - Polynomials")
	pp := folder(c10, "Past Papers")
	file(pp, "Mathematics Board Paper 2023.pdf", 8)
	file(pp, "Science Sample Paper 2024.pdf", 8)
	eng := folder(c10, "English")
	chapter(eng, "Chapter 1 - A Letter to God")
	c9 := id("Class 9")
	chapter(folder(c9, "Science"), "Chapter 1 - Matter in Our Surroundings")
	chapter(folder(c9, "Mathematics"), "Chapter 1 - Number Systems")
	chapter(folder(id("Class 11"), "Physics"), "Chapter 1 - Units and Measurements")
	chapter(folder(id("Class 12"), "Chemistry"), "Chapter 1 - Solutions")
	return d
}

func (d *demoSource) RootID() string { return "root" }

func (d *demoSource) List(ctx context.Context, folderID string) ([]Remote, error) {
	return d.children[folderID], nil
}

func (d *demoSource) Fetch(ctx context.Context, id string, w io.Writer) error {
	r, ok := d.meta[id]
	if !ok || r.IsFolder {
		return fmt.Errorf("not found")
	}
	pages := int((r.Size - 1200) / 420)
	_, err := w.Write(makePDF(strings.TrimSuffix(r.Name, ".pdf"), pages))
	return err
}

func pdfEsc(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 32 || r > 126:
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// makePDF builds a small valid multi-page PDF for the demo library.
func makePDF(title string, pages int) []byte {
	if pages < 1 {
		pages = 1
	}
	var buf bytes.Buffer
	offs := []int{}
	obj := func(s string) {
		offs = append(offs, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	buf.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := []string{}
	for i := 0; i < pages; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+i*2))
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i := 0; i < pages; i++ {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+i*2))
		var c strings.Builder
		fmt.Fprintf(&c, "BT /F1 22 Tf 60 780 Td (%s) Tj ET\n", pdfEsc(title))
		fmt.Fprintf(&c, "BT /F1 11 Tf 60 756 Td (GCM Convent School, Dirba - Demo material - Page %d of %d) Tj ET\n", i+1, pages)
		for l := 0; l < 30; l++ {
			fmt.Fprintf(&c, "BT /F1 12 Tf 60 %d Td (Sample line %d. Replace this demo file by uploading real PDFs to Google Drive.) Tj ET\n", 720-l*20, l+1)
		}
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", c.Len(), c.String()))
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&buf, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return buf.Bytes()
}
