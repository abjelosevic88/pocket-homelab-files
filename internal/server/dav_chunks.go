package server

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/webdav"

	"github.com/abjelosevic88/pocket-homelab-files/internal/store"
	"github.com/abjelosevic88/pocket-homelab-files/internal/vfs"
)

// Nextcloud chunked uploads over WebDAV: a client that knows them (the
// Nextcloud desktop app, rclone with vendor = nextcloud) sends a big file as
// many small PUTs, so a proxy that caps one request (Cloudflare: 100 MB) does
// not stop it.
//
//	MKCOL /remote.php/dav/uploads/<user>/<id>/          a folder for the pieces
//	PUT   /remote.php/dav/uploads/<user>/<id>/<n>       each piece
//	MOVE  /remote.php/dav/uploads/<user>/<id>/.file     Destination: …/dav/files/<user>/<path>
//	DELETE /remote.php/dav/uploads/<user>/<id>/         give up
//
// The pieces wait under data/uploads/dav/<uid>/ (left over ones go after a
// day); the MOVE puts them together, in the order of their names, into the
// file through the same checks as a plain WebDAV PUT.

var ncUploadsPrefix = regexp.MustCompile(`^/remote\.php/dav/uploads/[^/]+`)

func (s *Server) davUploadsRoot() string { return filepath.Join(s.cfg.DataDir, "uploads", "dav") }

func (s *Server) handleDAVUploads(w http.ResponseWriter, r *http.Request) {
	u, err := s.davUser(r)
	if errors.Is(err, errLinkScope) {
		writeErr(w, http.StatusForbidden, "this Pocket Core link does not allow "+r.Method)
		return
	}
	if err != nil || u == nil {
		w.Header().Set("WWW-Authenticate", `Basic realm="Pocket Files", charset="UTF-8"`)
		http.Error(w, "sign in with your email and an app password (Settings → WebDAV)", http.StatusUnauthorized)
		return
	}
	prefix := ncUploadsPrefix.FindString(r.URL.Path)
	if prefix == "" {
		http.NotFound(w, r)
		return
	}
	root := filepath.Join(s.davUploadsRoot(), strconv.FormatInt(u.ID, 10))
	if err := os.MkdirAll(root, 0o755); err != nil {
		http.Error(w, "cannot keep pieces", http.StatusInternalServerError)
		return
	}
	ctx := context.WithValue(r.Context(), userKey, u)
	rest := path.Clean("/" + strings.TrimPrefix(r.URL.Path, prefix))
	if r.Method == "MOVE" && path.Base(rest) == ".file" && path.Dir(rest) != "/" {
		s.finishDAVChunks(w, r.WithContext(ctx), u, filepath.Join(root, filepath.FromSlash(path.Dir(rest))))
		return
	}
	if r.Method == "MOVE" || r.Method == "COPY" {
		http.Error(w, "only .file can be moved out of an upload", http.StatusForbidden)
		return
	}
	h := &webdav.Handler{Prefix: prefix, FileSystem: webdav.Dir(root), LockSystem: webdav.NewMemLS()}
	h.ServeHTTP(w, r.WithContext(ctx))
}

// davTarget turns a Destination header into a name in the person's WebDAV tree.
func davTarget(dst string) (string, bool) {
	u, err := url.Parse(dst)
	if err != nil || u.Path == "" {
		return "", false
	}
	p := u.Path
	switch {
	case p == "/dav" || strings.HasPrefix(p, "/dav/"):
		p = strings.TrimPrefix(p, "/dav")
	case p == "/remote.php/webdav" || strings.HasPrefix(p, "/remote.php/webdav/"):
		p = strings.TrimPrefix(p, "/remote.php/webdav")
	case ncFilesPrefix.MatchString(p):
		p = strings.TrimPrefix(p, ncFilesPrefix.FindString(p))
	default:
		return "", false
	}
	p = vfs.Clean(p)
	return p, p != "/"
}

// chunkOrder sorts pieces by the number their name starts with ("00012",
// "000000000001024-000000000002047"), else by name.
func chunkOrder(names []string) {
	lead := func(s string) (int64, bool) {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		n, err := strconv.ParseInt(s[:i], 10, 64)
		return n, i > 0 && err == nil
	}
	sort.SliceStable(names, func(i, j int) bool {
		a, aok := lead(names[i])
		b, bok := lead(names[j])
		if aok && bok && a != b {
			return a < b
		}
		if aok != bok {
			return aok
		}
		return names[i] < names[j]
	})
}

func (s *Server) finishDAVChunks(w http.ResponseWriter, r *http.Request, u *store.User, dir string) {
	ctx := r.Context()
	name, ok := davTarget(r.Header.Get("Destination"))
	if !ok {
		http.Error(w, "the Destination is not in your files", http.StatusBadRequest)
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		http.Error(w, "no such upload", http.StatusNotFound)
		return
	}
	var names []string
	var total int64
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		names = append(names, e.Name())
		total += fi.Size()
	}
	chunkOrder(names)
	if want := r.Header.Get("OC-Total-Length"); want != "" {
		if n, err := strconv.ParseInt(want, 10, 64); err == nil && n != total {
			http.Error(w, fmt.Sprintf("the pieces add up to %d bytes, not %d", total, n), http.StatusBadRequest)
			return
		}
	}

	shares, mounts := s.davNames(ctx, u.ID)
	dfs := &davFS{s: s, uid: u.ID, home: s.homeSpace(u.ID), shares: shares, mounts: mounts}
	s.seedUser(ctx, u.ID)
	_, statErr := dfs.Stat(ctx, name)
	existed := statErr == nil
	if existed && r.Header.Get("Overwrite") == "F" {
		http.Error(w, "the file is there already", http.StatusPreconditionFailed)
		return
	}
	f, err := dfs.OpenFile(ctx, name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		switch {
		case os.IsPermission(err):
			http.Error(w, "you cannot write there", http.StatusForbidden)
		case os.IsNotExist(err):
			http.Error(w, "the folder is missing", http.StatusConflict)
		default:
			s.log.Warn("webdav chunks", "err", err)
			http.Error(w, "could not write the file", http.StatusInternalServerError)
		}
		return
	}
	werr := func() error {
		for _, n := range names {
			c, err := os.Open(filepath.Join(dir, n))
			if err != nil {
				return err
			}
			_, err = io.Copy(f, c)
			c.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}()
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		s.log.Warn("webdav chunks", "err", werr)
		http.Error(w, "could not write the file", http.StatusInternalServerError)
		return
	}
	_ = os.RemoveAll(dir)

	sp, rel, _, _ := dfs.resolve(name)
	if sp != nil {
		if secs, err := strconv.ParseInt(r.Header.Get("X-OC-Mtime"), 10, 64); err == nil && secs > 0 {
			if abs, err := sp.Resolve(rel); err == nil && os.Chtimes(abs, time.Now(), time.Unix(secs, 0)) == nil {
				w.Header().Set("X-OC-MTime", "accepted")
			}
		}
		s.indexTouch(sp, path.Dir(vfs.Clean(rel)))
	}
	s.touch()
	if fi, err := dfs.Stat(ctx, name); err == nil {
		etag := fmt.Sprintf(`"%x%x"`, fi.ModTime().UnixNano(), fi.Size())
		w.Header().Set("ETag", etag)
		w.Header().Set("OC-ETag", etag)
	}
	h := fnv.New64a()
	fmt.Fprintf(h, "%d:%s", u.ID, name)
	w.Header().Set("OC-FileId", fmt.Sprintf("%016x", h.Sum64()))
	if existed {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

// cleanDAVUploads drops pieces of uploads left for a day.
func (s *Server) cleanDAVUploads() {
	cut := time.Now().Add(-24 * time.Hour)
	users, _ := os.ReadDir(s.davUploadsRoot())
	for _, us := range users {
		base := filepath.Join(s.davUploadsRoot(), us.Name())
		ups, _ := os.ReadDir(base)
		for _, up := range ups {
			if fi, err := up.Info(); err == nil && fi.ModTime().Before(cut) {
				_ = os.RemoveAll(filepath.Join(base, up.Name()))
			}
		}
	}
}
