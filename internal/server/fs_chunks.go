package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-files/internal/store"
	"github.com/abjelosevic88/pocket-homelab-files/internal/vfs"
)

// Uploads in pieces from the file browser. A proxy in front of the box may
// cap one request (Cloudflare: 100 MB), so big files go up as several PUTs
// into a temp file and land in the folder once the last piece is in.
//
//	POST   /fs/uploads                {space, path, name, size, conflict, mtime} → {id, chunk_mb}
//	PUT    /fs/uploads/{id}?offset=N  one piece                                  → {size}
//	POST   /fs/uploads/{id}/finish                                               → the entry
//	DELETE /fs/uploads/{id}                                                      → cancelled

type fsUploadExtra struct {
	Space    string `json:"space"`
	Dir      string `json:"dir"`
	Conflict string `json:"conflict"`
	Mtime    int64  `json:"mtime"`
}

func uploadOwner(uid int64) string { return "user:" + strconv.FormatInt(uid, 10) }

func (s *Server) handleStartFSUpload(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Space    string `json:"space"`
		Path     string `json:"path"`
		Name     string `json:"name"`
		Size     int64  `json:"size"`
		Conflict string `json:"conflict"`
		Mtime    int64  `json:"mtime"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Name == "" {
		writeErr(w, http.StatusBadRequest, "name is required")
		return
	}
	if in.Size < 0 {
		writeErr(w, http.StatusBadRequest, "bad size")
		return
	}
	sp, err := s.space(r.Context(), me(r), in.Space)
	if err != nil {
		s.fail(w, err, "open")
		return
	}
	if !sp.Writable() {
		s.fail(w, vfs.ErrForbidden, "upload")
		return
	}
	dir := vfs.Clean(in.Path)
	if err := reserved(sp, vfs.Join(dir, strings.Split(strings.Trim(in.Name, "/"), "/")[0])); err != nil {
		s.fail(w, err, "upload")
		return
	}
	extra, _ := json.Marshal(fsUploadExtra{Space: in.Space, Dir: dir, Conflict: in.Conflict, Mtime: in.Mtime})
	u := &store.Upload{Owner: uploadOwner(me(r)), Name: in.Name, Size: in.Size, Extra: string(extra)}
	u.Temp = filepath.Join(s.cfg.DataDir, "uploads", store.NewID(20)+".part")
	if err := s.store.CreateUpload(r.Context(), u); err != nil {
		s.fail(w, err, "upload")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "chunk_mb": s.cfg.PublicUploadMB})
}

func (s *Server) handleFSUploadChunk(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUpload(r.Context(), uploadOwner(me(r)), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "no such upload")
		return
	}
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	body := http.MaxBytesReader(w, r.Body, (s.cfg.PublicUploadMB+1)<<20)
	size, err := appendChunk(u.Temp, offset, u.Size, body)
	if err != nil {
		if ce, ok := err.(chunkErr); ok {
			writeJSON(w, ce.status, map[string]any{"error": ce.msg, "size": size})
			return
		}
		s.fail(w, err, "upload")
		return
	}
	_ = s.store.SetUploadReceived(r.Context(), u.ID, size)
	writeJSON(w, http.StatusOK, map[string]any{"size": size})
}

func (s *Server) handleFinishFSUpload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.store.GetUpload(ctx, uploadOwner(me(r)), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "no such upload")
		return
	}
	fi, err := os.Stat(u.Temp)
	if (err != nil && u.Size > 0) || (err == nil && fi.Size() != u.Size) {
		writeErr(w, http.StatusConflict, "the file is not complete yet")
		return
	}
	var extra fsUploadExtra
	_ = json.Unmarshal([]byte(u.Extra), &extra)
	sp, err := s.space(ctx, me(r), extra.Space)
	if err != nil {
		s.fail(w, err, "open")
		return
	}
	if u.Size == 0 {
		if f, err := os.Create(u.Temp); err == nil {
			f.Close()
		}
	}
	f, err := os.Open(u.Temp)
	if err != nil {
		s.fail(w, err, "upload")
		return
	}
	var mtime time.Time
	if extra.Mtime > 0 {
		mtime = time.UnixMilli(extra.Mtime)
	}
	e, err := sp.Write(extra.Dir, u.Name, f, extra.Conflict, mtime)
	f.Close()
	_ = os.Remove(u.Temp)
	_ = s.store.DeleteUpload(ctx, u.ID)
	if err != nil {
		s.fail(w, err, "upload")
		return
	}
	s.touch()
	s.indexTouch(sp, extra.Dir)
	if e == nil {
		writeJSON(w, http.StatusOK, map[string]any{"skipped": true})
		return
	}
	s.publish(ctx, "files.uploaded", "file:"+sp.ID+":"+e.Path, me(r), map[string]any{"space": sp.ID, "path": e.Path, "name": e.Name, "size": e.Size, "mime": e.Mime})
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) handleCancelFSUpload(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUpload(r.Context(), uploadOwner(me(r)), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "no such upload")
		return
	}
	_ = os.Remove(u.Temp)
	_ = s.store.DeleteUpload(r.Context(), u.ID)
	w.WriteHeader(http.StatusNoContent)
}
