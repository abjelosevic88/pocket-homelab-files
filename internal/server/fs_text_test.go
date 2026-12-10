package server

import (
	"archive/zip"
	"bytes"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// ?as=text reads documents as text, so an assistant can read a PDF or a Word file from Files.
func TestRawAsText(t *testing.T) {
	s, h := testServer(t)
	alice := newPerson(t, s, h, "alice@example.com", "admin")
	put := func(name, body string) {
		if w, _ := alice.do("PUT", "/api/v1/fs/upload?"+url.Values{"space": {"home"}, "path": {"/"}, "name": {name}}.Encode(), body); w.Code != 200 && w.Code != 201 {
			t.Fatalf("upload %s: %d %s", name, w.Code, w.Body.String())
		}
	}
	read := func(name string) (int, string) {
		w, _ := alice.do("GET", "/api/v1/fs/raw?"+url.Values{"space": {"home"}, "path": {"/" + name}, "as": {"text"}}.Encode(), nil)
		return w.Code, w.Body.String()
	}

	put("notes.md", "# Plan\nćevapi")
	if code, body := read("notes.md"); code != 200 || body != "# Plan\nćevapi" {
		t.Fatalf("text file: %d %q", code, body)
	}

	var doc bytes.Buffer
	z := zip.NewWriter(&doc)
	part, _ := z.Create("word/document.xml")
	part.Write([]byte(`<w:document><w:body><w:p><w:r><w:t>Ugovor o zakupu</w:t></w:r></w:p></w:body></w:document>`))
	z.Close()
	put("Ugovor.docx", doc.String())
	if code, body := read("Ugovor.docx"); code != 200 || !strings.Contains(body, "Ugovor o zakupu") {
		t.Fatalf("docx: %d %q", code, body)
	}

	put("photo.jpg", "\xff\xd8\xff\xe0\x00\x10JFIF\x00")
	if code, body := read("photo.jpg"); code != 422 || !strings.Contains(body, "no text to read") {
		t.Fatalf("picture: %d %q", code, body)
	}

	// without as=text the bytes come back as they are
	if w, _ := alice.do("GET", "/api/v1/fs/raw?space=home&path=/photo.jpg", nil); w.Code != 200 || w.Body.String() != "\xff\xd8\xff\xe0\x00\x10JFIF\x00" {
		t.Fatalf("raw changed: %d", w.Code)
	}

	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed")
	}
	put("Izvod.pdf", minimalPDF("JIB 4405080580007"))
	if code, body := read("Izvod.pdf"); code != 200 || !strings.Contains(body, "4405080580007") {
		t.Fatalf("pdf: %d %q", code, body)
	}
	put("Scan.pdf", minimalPDF(""))
	if code, body := read("Scan.pdf"); code != 422 || !strings.Contains(body, "scan") {
		t.Fatalf("pdf without text: %d %q", code, body)
	}
}

// minimalPDF is a one-page PDF showing text (none when empty), with a correct xref table.
func minimalPDF(text string) string {
	content := "BT /F1 12 Tf 72 720 Td (" + text + ") Tj ET"
	if text == "" {
		content = "0 0 m 10 10 l S"
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		"<< /Length " + strconv.Itoa(len(content)) + " >>\nstream\n" + content + "\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offs := []int{}
	for i, o := range objs {
		offs = append(offs, b.Len())
		b.WriteString(strconv.Itoa(i+1) + " 0 obj\n" + o + "\nendobj\n")
	}
	xref := b.Len()
	b.WriteString("xref\n0 " + strconv.Itoa(len(objs)+1) + "\n0000000000 65535 f \n")
	for _, o := range offs {
		s := strconv.Itoa(o)
		b.WriteString(strings.Repeat("0", 10-len(s)) + s + " 00000 n \n")
	}
	b.WriteString("trailer\n<< /Size " + strconv.Itoa(len(objs)+1) + " /Root 1 0 R >>\nstartxref\n" + strconv.Itoa(xref) + "\n%%EOF\n")
	return b.String()
}
