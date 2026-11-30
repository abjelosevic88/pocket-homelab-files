package server

import (
	"strings"
	"testing"
)

// Big files from the browser go up in pieces (a proxy may cap one request).
func TestChunkedUploadFromBrowser(t *testing.T) {
	s, h := testServer(t)
	alice := newPerson(t, s, h, "alice@example.com", "admin")
	bob := newPerson(t, s, h, "bob@example.com", "member")

	w, out := alice.do("POST", "/api/v1/fs/uploads", map[string]any{"space": "home", "path": "/", "name": "Big/movie.bin", "size": 10, "mtime": 1700000000000})
	if w.Code != 200 {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	id, _ := out["id"].(string)
	if out["chunk_mb"] == nil || id == "" {
		t.Fatalf("start gave %v", out)
	}
	if w, _ := bob.do("PUT", "/api/v1/fs/uploads/"+id+"?offset=0", "01234"); w.Code != 404 {
		t.Fatalf("someone else's upload took a piece: %d", w.Code)
	}
	if w, _ := alice.do("PUT", "/api/v1/fs/uploads/"+id+"?offset=0", "01234"); w.Code != 200 {
		t.Fatalf("piece 1: %d %s", w.Code, w.Body.String())
	}
	if w, _ := alice.do("POST", "/api/v1/fs/uploads/"+id+"/finish", nil); w.Code != 409 {
		t.Fatalf("finished half a file: %d", w.Code)
	}
	if w, out := alice.do("PUT", "/api/v1/fs/uploads/"+id+"?offset=9", "x"); w.Code != 409 || jsonNum(out["size"]) != "5" {
		t.Fatalf("wrong offset: %d %v", w.Code, out)
	}
	if w, _ := alice.do("PUT", "/api/v1/fs/uploads/"+id+"?offset=5", "567890"); w.Code != 413 {
		t.Fatalf("more than announced: %d", w.Code)
	}
	if w, _ := alice.do("PUT", "/api/v1/fs/uploads/"+id+"?offset=5", "56789"); w.Code != 200 {
		t.Fatalf("piece 2: %d", w.Code)
	}
	w, out = alice.do("POST", "/api/v1/fs/uploads/"+id+"/finish", nil)
	if w.Code != 200 || out["path"] != "/Big/movie.bin" {
		t.Fatalf("finish: %d %s", w.Code, w.Body.String())
	}
	if w, _ := alice.do("GET", "/api/v1/fs/raw?space=home&path=/Big/movie.bin", nil); w.Body.String() != "0123456789" {
		t.Fatalf("content %q", w.Body.String())
	}

	// cancel drops it
	_, out = alice.do("POST", "/api/v1/fs/uploads", map[string]any{"space": "home", "path": "/", "name": "x.bin", "size": 3})
	id, _ = out["id"].(string)
	if w, _ := alice.do("DELETE", "/api/v1/fs/uploads/"+id, nil); w.Code != 204 {
		t.Fatalf("cancel: %d", w.Code)
	}
	if w, _ := alice.do("PUT", "/api/v1/fs/uploads/"+id+"?offset=0", "abc"); w.Code != 404 {
		t.Fatalf("cancelled upload still open: %d", w.Code)
	}
}

// Nextcloud-style chunked uploads over WebDAV (Nextcloud desktop, rclone vendor=nextcloud).
func TestWebDAVChunkedUpload(t *testing.T) {
	s, h := testServer(t)
	alice := newPerson(t, s, h, "alice@example.com", "admin")
	alice.basic = true
	bob := newPerson(t, s, h, "bob@example.com", "member")
	bob.basic = true

	if w, _ := alice.do("MKCOL", "/dav/Videos", nil); w.Code != 201 {
		t.Fatalf("mkcol: %d", w.Code)
	}
	up := "/remote.php/dav/uploads/alice/rclone-chunked-upload-abc"
	if w, _ := alice.do("MKCOL", up, nil); w.Code != 201 {
		t.Fatalf("mkcol upload: %d %s", w.Code, w.Body.String())
	}
	// pieces arrive out of order; names are numbers of different widths
	for _, p := range [][2]string{{"10", "C"}, {"2", "B"}, {"1", "A"}} {
		if w, _ := alice.do("PUT", up+"/"+p[0], p[1]); w.Code != 201 {
			t.Fatalf("put piece %s: %d", p[0], w.Code)
		}
	}
	if w, _ := bob.do("MOVE", "/remote.php/dav/uploads/bob/rclone-chunked-upload-abc/.file", nil, "Destination", "https://files.example/remote.php/dav/files/bob/x.bin"); w.Code != 404 {
		t.Fatalf("bob reached alice's pieces: %d", w.Code)
	}
	if w, _ := alice.do("MOVE", up+"/.file", nil, "Destination", "https://files.example/remote.php/dav/files/alice/Videos/clip.mp4", "OC-Total-Length", "4"); w.Code != 400 {
		t.Fatalf("wrong total accepted: %d", w.Code)
	}
	w, _ := alice.do("MOVE", up+"/.file", nil, "Destination", "https://files.example/remote.php/dav/files/alice/Videos/clip.mp4", "OC-Total-Length", "3", "X-OC-Mtime", "1700000000")
	if w.Code != 201 || w.Header().Get("ETag") == "" || w.Header().Get("OC-FileId") == "" || w.Header().Get("X-OC-MTime") != "accepted" {
		t.Fatalf("move: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	if w, _ := alice.do("GET", "/dav/Videos/clip.mp4", nil); w.Body.String() != "ABC" {
		t.Fatalf("content %q", w.Body.String())
	}
	if w, _ := alice.do("PROPFIND", up, nil, "Depth", "0"); w.Code != 404 {
		t.Fatalf("pieces left behind: %d", w.Code)
	}
	// into a missing folder, and out of the person's files
	alice.do("MKCOL", up, nil)
	alice.do("PUT", up+"/1", "z")
	if w, _ := alice.do("MOVE", up+"/.file", nil, "Destination", "/remote.php/dav/files/alice/Nope/z.txt"); w.Code != 409 {
		t.Fatalf("missing folder: %d", w.Code)
	}
	if w, _ := alice.do("MOVE", up+"/.file", nil, "Destination", "/etc/passwd"); w.Code != 400 {
		t.Fatalf("outside destination: %d", w.Code)
	}
	// a ../ in the destination is cleaned inside the home folder
	if w, _ := alice.do("MOVE", up+"/.file", nil, "Destination", "/dav/../../z.txt"); w.Code != 201 {
		t.Fatalf("cleaned destination: %d", w.Code)
	}
	if w, _ := alice.do("GET", "/dav/z.txt", nil); w.Body.String() != "z" {
		t.Fatalf("traversal went somewhere else")
	}
	if w, _ := alice.do("MOVE", up, nil, "Destination", "/remote.php/dav/uploads/alice/other"); w.Code != 403 {
		t.Fatalf("plain move inside uploads: %d", w.Code)
	}
}

func TestChunkOrder(t *testing.T) {
	n := []string{"000000000001024-000000000002047", "10", "2", "000000000000000-000000000001023", "zz", "1"}
	chunkOrder(n)
	got := strings.Join(n, ",")
	want := "000000000000000-000000000001023,1,2,10,000000000001024-000000000002047,zz"
	if got != want {
		t.Fatalf("got %s", got)
	}
}
