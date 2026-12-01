package server

import (
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-files/internal/vfs"
)

// Listed fields only (docs/records.md in pocket-homelab-core): a reader that
// only analyses, such as Pocket Insights, gets the metadata of the files in
// the person's own home through GET /api/v1/pocket/records under its own
// link scope, pocket:records. Never what is inside a file, never where it
// sits on the server's disk, never a share link: only the fields below leave
// the app, whatever the walk sees.
//
// Only "My files", like Pocket Move: never a server folder, a connected
// drive's own place or what others share with the person. Hidden files and
// unfinished uploads are left out, as in the app.

// The listing is bounded: the walk stops after recordsMaxWalk entries and
// only the recordsMaxFiles most recently changed files are listed (the
// answer's meta says so in "window").
var (
	recordsMaxFiles = 50000
	recordsMaxWalk  = 500000
)

var fileRecordFields = []string{"id", "name", "mime", "size", "folder", "created_at", "modified_at", "shared"}

// records is the route's shape; the server binds the listing (recordsHandler).
var records = &core.Records{Schema: "1", Kinds: []core.RecordKind{{Kind: "file", Fields: fileRecordFields}}}

// fileRecord is one file as listed. folder is the folder it is in, relative
// to the person's home ("/" = the top of My files).
type fileRecord struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Mime       string `json:"mime"`
	Size       int64  `json:"size"`
	Folder     string `json:"folder"`
	CreatedAt  string `json:"created_at"`
	ModifiedAt string `json:"modified_at"`
	Shared     bool   `json:"shared"`
}

func (s *Server) recordsHandler() http.HandlerFunc {
	rs := *records
	rs.Meta = func(r *http.Request) (map[string]any, error) {
		return map[string]any{"app": "pocket-files", "version": Version,
			"window": fmt.Sprintf("the %d most recently changed files in My files (not server folders, connected drives or what others share)", recordsMaxFiles)}, nil
	}
	rs.Kinds = []core.RecordKind{{Kind: "file", Fields: fileRecordFields, List: s.listFileRecords}}
	return rs.Handler()
}

// listFileRecords walks the person's home: file names, sizes and dates only.
func (s *Server) listFileRecords(r *http.Request) (map[string]any, error) {
	ctx, uid := r.Context(), me(r)
	s.seedUser(ctx, uid)
	sp := s.homeSpace(uid)
	var files []vfs.Entry
	trim := func() {
		sort.Slice(files, func(i, j int) bool {
			if !files[i].Modified.Equal(files[j].Modified) {
				return files[i].Modified.After(files[j].Modified)
			}
			return files[i].Path < files[j].Path
		})
		if len(files) > recordsMaxFiles {
			files = files[:recordsMaxFiles]
		}
	}
	seen := 0
	err := sp.Walk("/", false, func(e *vfs.Entry) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if seen++; seen > recordsMaxWalk {
			return errStopWalk
		}
		if !e.IsDir {
			files = append(files, *e)
			if len(files) >= 2*recordsMaxFiles {
				trim()
			}
		}
		return nil
	})
	if err != nil && err != errStopWalk {
		return nil, err
	}
	trim()

	ids, err := s.store.ItemIDsIn(ctx, uid, "home")
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, f := range files {
		if ids[f.Path] == 0 {
			missing = append(missing, f.Path)
		}
	}
	if len(missing) > 0 {
		made, err := s.store.ItemIDs(ctx, uid, "home", missing, make([]bool, len(missing)))
		if err != nil {
			return nil, err
		}
		for p, id := range made {
			ids[p] = id
		}
	}
	shared := s.sharedRoots(r, uid)
	out := make(map[string]any, len(files))
	for _, f := range files {
		id := ids[f.Path]
		if id == 0 {
			continue
		}
		mod := f.Modified.UTC()
		created := mod
		if bt, ok := birthTime(filepath.Join(sp.Root, filepath.FromSlash(f.Path))); ok {
			created = bt.UTC().Truncate(time.Second)
		}
		out[fmt.Sprint(id)] = fileRecord{ID: id, Name: f.Name, Mime: f.Mime, Size: f.Size, Folder: path.Dir(f.Path),
			CreatedAt: created.Format(time.RFC3339), ModifiedAt: mod.Format(time.RFC3339), Shared: underAny(f.Path, shared)}
	}
	return out, nil
}

// errStopWalk ends a walk that reached its bound.
var errStopWalk = fmt.Errorf("walk bound reached")

// sharedRoots are the paths in the person's home that others reach: shared
// with people, or handed out as a live link.
func (s *Server) sharedRoots(r *http.Request, uid int64) []string {
	var out []string
	for p := range s.store.SharedPaths(r.Context(), uid) {
		out = append(out, vfs.Clean(p))
	}
	if sends, err := s.store.ListSends(r.Context(), uid); err == nil {
		for _, sd := range sends {
			if sd.Kind == "live" && sd.LiveSpace == "home" && sd.Status == "ready" {
				for _, p := range sd.LivePaths {
					out = append(out, vfs.Clean(p))
				}
			}
		}
	}
	return out
}

// underAny: p is one of roots or inside one of them.
func underAny(p string, roots []string) bool {
	for _, root := range roots {
		if p == root || root == "/" || strings.HasPrefix(p, strings.TrimSuffix(root, "/")+"/") {
			return true
		}
	}
	return false
}
