package server

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/abjelosevic88/pocket-homelab-files/internal/search"
)

// textMax is how much text one read answers with: Pocket Core passes up to 512 KiB of a
// text answer to an assistant, so this stays under it with room for the note at the end.
const textMax = 500 << 10

// serveText answers GET /fs/raw?as=text: the readable text of a file, so an assistant
// (pocket_files_read_text through Pocket Core) can read a PDF, a Word or Excel file or a
// presentation the same way as a text file. Documents go through the same extraction as
// the search index (pdftotext, Office/OpenDocument/EPUB XML; nothing in them runs); text
// files come back as they are. Anything else (pictures, audio, archives) is refused with
// a reason the assistant can pass on.
func serveText(w http.ResponseWriter, r *http.Request, f *os.File, name string) {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	var text string
	if search.Document(ext) {
		t, err := search.Extract(r.Context(), f.Name(), ext)
		if err != nil {
			writeErr(w, http.StatusUnprocessableEntity, "Could not read the text of "+name+": it may be encrypted or damaged")
			return
		}
		if strings.TrimSpace(t) == "" {
			msg := "There is no text in " + name
			if ext == "pdf" {
				msg += ": it is probably a scan (pictures of pages). Pocket Documents can read scans"
			}
			writeErr(w, http.StatusUnprocessableEntity, msg)
			return
		}
		text = t
		if len(t) >= search.MaxText-64 {
			text += "\n\n[Only the first part of the document's text is here]"
		}
	} else {
		b, err := io.ReadAll(io.LimitReader(f, textMax+1))
		if err != nil {
			writeErr(w, http.StatusUnprocessableEntity, "Could not read "+name)
			return
		}
		cut := len(b) > textMax
		if cut {
			b = b[:textMax]
			for len(b) > 0 && !utf8.Valid(b) && len(b) > textMax-4 {
				b = b[:len(b)-1]
			}
		}
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			kind := "a ." + ext + " file"
			if ext == "" {
				kind = "not a text file"
			}
			writeErr(w, http.StatusUnprocessableEntity, name+" is "+kind+" with no text to read: text, PDF, Word, Excel, PowerPoint, OpenDocument and EPUB files can be read")
			return
		}
		text = string(b)
		if cut {
			text += "\n\n[Cut at 500 KiB: the rest of the file is not here]"
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.WriteString(w, text)
}
