package server

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-files/internal/search"
	"github.com/abjelosevic88/pocket-homelab-files/internal/store"
	"github.com/abjelosevic88/pocket-homelab-files/internal/vfs"
)

// Item addresses and "Attach from Pocket" (docs/refs.md and docs/attach.md
// in pocket-homelab-core).
//
// A file or folder gets a short id the first time something needs its
// address (pocket://files/file/12): Core's picker lists it, or the person
// copies its link. The id is the person's own (item_ids): it opens at
// /file/12 or /folder/12 only for them, and only while they may still open
// the place it is in. A rename or move takes it along (followMove).
//
// The picker lists what the app's own search finds for the person: My
// files, the folders shared with them, their drives, and (when they type
// words) the server folders they were let into. Nothing is copied.

// entities are the kinds of item another app may point to, and where the web
// app opens one (main.tsx: /file/:id and /folder/:id find it and open it in
// its folder).
var entities = []core.Entity{
	{Kind: "file", Name: "File", Path: "/file/{id}"},
	{Kind: "folder", Name: "Folder", Path: "/folder/{id}"},
}

// attachDepth is how far the picker can page through one list.
const attachDepth = 500

// attachExts are the extensions the picker turns its accepted types into, so
// the index is asked for those files only (a person with many photos still
// gets their PDFs). Files with other extensions are still kept when their
// type is accepted and the index finds them by other means.
var attachExts = strings.Fields(`jpg jpeg png gif webp heic heif avif bmp tif tiff svg dng cr2 cr3 nef arw raf orf rw2
	mp4 m4v mov webm mkv avi wmv 3gp mpg mpeg
	mp3 m4a aac flac wav ogg oga opus wma aif aiff
	pdf txt md csv tsv json xml yaml yml html htm rtf epub
	doc docx xls xlsx ppt pptx odt ods odp pages numbers key
	zip tar gz tgz 7z rar ics vcf eml`)

// itemURL is where the web app opens one of the person's item ids.
func itemURL(id int64, isDir bool) string {
	if isDir {
		return "/folder/" + strconv.FormatInt(id, 10)
	}
	return "/file/" + strconv.FormatInt(id, 10)
}

// acceptExts turns the picker's accepted types into extensions; nil when it
// accepts anything or none of the known extensions fit.
func acceptExts(q core.AttachQuery) []string {
	if len(q.Accept) == 0 {
		return nil
	}
	var out []string
	for _, e := range attachExts {
		if q.Accepts(vfs.MimeOf("x." + e)) {
			out = append(out, e)
		}
	}
	return out
}

// pocketAttach lists the person's files for Core's picker: the newest first
// without words, else what the app's search finds, files only, in the types
// asked for. The cursor is how many of the list came before.
func (s *Server) pocketAttach(r *http.Request, q core.AttachQuery) (*core.AttachResults, error) {
	out := &core.AttachResults{}
	if q.Kind != "" && q.Kind != "file" {
		return out, nil
	}
	if s.search == nil {
		return nil, errNoIndex
	}
	offset := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil || n < 0 || n >= attachDepth {
			return out, nil
		}
		offset = n
	}
	limit := q.Limit
	if limit <= 0 || limit > 60 {
		limit = 30
	}
	ctx, uid := r.Context(), me(r)
	scopes := s.searchScopes(ctx, uid)
	var sq search.Query
	if strings.TrimSpace(q.Q) == "" {
		// The newest first, without the server folders: other programs fill
		// those (the same list as the Recent files widget).
		sq = search.Query{Type: "file"}
		own := scopes[:0:0]
		for _, sc := range scopes {
			if !strings.HasPrefix(sc.Space, "mount:") {
				own = append(own, sc)
			}
		}
		scopes = own
	} else {
		sq = search.Parse(q.Q)
		sq.Type = "file"
	}
	if len(sq.Exts) == 0 {
		sq.Exts = acceptExts(q)
	}
	want := offset + limit + 1
	if len(q.Accept) > 0 {
		want = attachDepth // some may not be of the types asked for
	}
	hits, err := s.search.Search(ctx, sq, scopes, min(want, attachDepth))
	if err != nil {
		return nil, err
	}
	kept := hits[:0]
	for _, h := range hits {
		if !h.IsDir && q.Accepts(vfs.MimeOf(h.Name)) {
			kept = append(kept, h)
		}
	}
	if offset >= len(kept) {
		return out, nil
	}
	page := kept[offset:min(offset+limit, len(kept))]
	if offset+limit < len(kept) {
		out.Next = strconv.Itoa(offset + limit)
	}
	ids, err := s.itemIDs(ctx, uid, page)
	if err != nil {
		return nil, err
	}
	places := s.placeNames(ctx, uid)
	for _, h := range page {
		id := ids[h.Space+"\x00"+h.Path]
		out.Items = append(out.Items, core.AttachItem{
			ID: strconv.FormatInt(id, 10), Kind: "file", Title: h.Name,
			Sub:  places[h.Space] + strings.TrimSuffix(h.Folder, "/"),
			Mime: vfs.MimeOf(h.Name), Size: h.Size, Date: h.Modified.UTC().Format(time.RFC3339),
			URL: itemURL(id, false), Thumb: thumbable(h.Name, h.Size),
		})
	}
	return out, nil
}

// itemIDs gives the item ids of search hits, keyed by space + "\x00" + path.
func (s *Server) itemIDs(ctx context.Context, uid int64, hits []search.Hit) (map[string]int64, error) {
	bySpace := map[string][]search.Hit{}
	for _, h := range hits {
		bySpace[h.Space] = append(bySpace[h.Space], h)
	}
	out := map[string]int64{}
	for space, list := range bySpace {
		paths, dirs := make([]string, len(list)), make([]bool, len(list))
		for i, h := range list {
			paths[i], dirs[i] = h.Path, h.IsDir
		}
		got, err := s.store.ItemIDs(ctx, uid, space, paths, dirs)
		if err != nil {
			return nil, err
		}
		for p, id := range got {
			out[space+"\x00"+p] = id
		}
	}
	return out, nil
}

// openItem finds one of the person's item ids and the place it is in, while
// they may still open it.
func (s *Server) openItem(r *http.Request, raw string) (*store.Item, *vfs.Space, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return nil, nil, store.ErrNotFound
	}
	it, err := s.store.ItemByID(r.Context(), me(r), id)
	if err != nil {
		return nil, nil, err
	}
	sp, err := s.space(r.Context(), me(r), it.Space)
	if err != nil {
		return nil, nil, store.ErrNotFound
	}
	return it, sp, nil
}

// pocketAttachThumb answers a small picture of a picked file:
// GET /api/v1/pocket/attach/{id}/thumb (a JPEG of at most 320 pixels).
func (s *Server) pocketAttachThumb(w http.ResponseWriter, r *http.Request) {
	it, sp, err := s.openItem(r, chi.URLParam(r, "id"))
	if err != nil || it.IsDir || !thumbable(it.Path, 0) {
		http.NotFound(w, r)
		return
	}
	abs, err := sp.Resolve(it.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveThumb(w, r, abs, 320)
}

type itemView struct {
	ID    int64  `json:"id"`
	Kind  string `json:"kind"`
	Space string `json:"space"`
	Path  string `json:"path"`
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
	URL   string `json:"url"`
}

func viewOf(id int64, space, p string, isDir bool) itemView {
	kind := "file"
	if isDir {
		kind = "folder"
	}
	return itemView{ID: id, Kind: kind, Space: space, Path: p, Name: path.Base(p), IsDir: isDir, URL: itemURL(id, isDir)}
}

// handleItem tells the web app where an address points: GET /items/{id}
// (the /file/:id and /folder/:id pages).
func (s *Server) handleItem(w http.ResponseWriter, r *http.Request) {
	it, sp, err := s.openItem(r, chi.URLParam(r, "id"))
	if err == nil {
		if _, err = sp.Stat(it.Path); err != nil {
			err = store.ErrNotFound
		}
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "This file is gone, or you can no longer open it.")
			return
		}
		s.fail(w, err, "item")
		return
	}
	writeJSON(w, http.StatusOK, viewOf(it.ID, it.Space, it.Path, it.IsDir))
}

// handleItemID answers the id a file or folder has, without making one:
// GET /items?space=&path= ({"id": 0} when nothing points to it yet).
func (s *Server) handleItemID(w http.ResponseWriter, r *http.Request) {
	space := firstNonEmpty(r.URL.Query().Get("space"), "home")
	writeJSON(w, http.StatusOK, map[string]int64{"id": s.store.ItemID(r.Context(), me(r), space, vfs.Clean(r.URL.Query().Get("path")))})
}

// handleMakeItemID gives a file or folder its address, for "Copy link":
// POST /items {"space", "path"}.
func (s *Server) handleMakeItemID(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Space string `json:"space"`
		Path  string `json:"path"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	space := firstNonEmpty(in.Space, "home")
	sp, err := s.space(r.Context(), me(r), space)
	if err != nil {
		s.fail(w, err, "open")
		return
	}
	p := vfs.Clean(in.Path)
	e, err := sp.Stat(p)
	if err != nil {
		s.fail(w, err, "stat")
		return
	}
	ids, err := s.store.ItemIDs(r.Context(), me(r), space, []string{p}, []bool{e.IsDir})
	if err != nil {
		s.fail(w, err, "item")
		return
	}
	writeJSON(w, http.StatusOK, viewOf(ids[p], space, p, e.IsDir))
}
