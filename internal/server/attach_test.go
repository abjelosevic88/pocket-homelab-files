package server

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"strings"
	"testing"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
)

// pngBytes is a small real picture, so a thumbnail can be made of it.
func pngBytes(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := 0; x < 40; x++ {
		img.Set(x, x%30, color.RGBA{200, 30, 30, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func attachFor(t *testing.T, c *client, query string, want int) map[string]any {
	t.Helper()
	out := pocketFor(t, c, core.AttachPath+"?"+query, want)
	if got := rows(t, out); len(got) != want {
		t.Fatalf("attach %q: %d items, want %d: %s", query, len(got), want, titles(got))
	}
	return out
}

// attachPeople is twoPeople with what the picker lists: Alice's picture, a
// PDF and the tax return, newest last, and Bob's shared and private notes.
func attachPeople(t *testing.T) (s *Server, alice, bob *client, share string) {
	t.Helper()
	s, _, alice, bob, share, _ = twoPeople(t)
	now := time.Now()
	uploadDated(t, alice, "home", "/Pictures", "Beach.png", pngBytes(t), now.Add(-time.Hour))
	uploadDated(t, alice, "home", "/Papers", "Lease.pdf", "%PDF-1.4 lease", now.Add(-48*time.Hour))
	attachFor(t, alice, "", 4) // her three and Bob's shared plan, once the index has them
	attachFor(t, bob, "", 2)
	return s, alice, bob, share
}

func TestPocketAttach(t *testing.T) {
	s, alice, bob, share := attachPeople(t)

	// Without words: the newest first, her own and what Bob shared with her; never
	// Bob's private notes, never the server folder (other programs fill it).
	list := rows(t, attachFor(t, alice, "", 4))
	if got := titles(list); strings.Contains(got, "diary") || strings.Contains(got, "film") || list[3]["title"] != "Lease.pdf" || list[2]["title"] != "Beach.png" {
		t.Fatalf("alice's list: %s", got)
	}
	byTitle := map[string]map[string]any{}
	for _, it := range list {
		byTitle[it["title"].(string)] = it
		if it["kind"] != "file" || it["url"] != "/file/"+it["id"].(string) || it["date"] == "" {
			t.Fatalf("item: %v", it)
		}
	}
	beach, lease := byTitle["Beach.png"], byTitle["Lease.pdf"]
	if beach["mime"] != "image/png" || beach["thumb"] != true || beach["sub"] != "My files/Pictures" {
		t.Fatalf("the picture: %v", beach)
	}
	if lease["mime"] != "application/pdf" || lease["thumb"] != nil || jsonNum(lease["size"]) != "14" {
		t.Fatalf("the pdf: %v", lease)
	}
	if plan := byTitle["plan.md"]; plan == nil || plan["sub"] != "Holiday" {
		t.Fatalf("the shared file: %v", plan)
	}

	// Bob's list is his own two; Alice's things are not in it.
	if got := titles(rows(t, attachFor(t, bob, "", 2))); !strings.Contains(got, "plan.md") || !strings.Contains(got, "diary.md") {
		t.Fatalf("bob's list: %s", got)
	}

	// Only the types asked for.
	if got := rows(t, attachFor(t, alice, "accept=application/pdf", 1)); got[0]["title"] != "Lease.pdf" {
		t.Fatalf("pdf only: %s", titles(got))
	}
	if got := rows(t, attachFor(t, alice, "accept=image/*", 1)); got[0]["title"] != "Beach.png" {
		t.Fatalf("pictures only: %s", titles(got))
	}
	if got := rows(t, attachFor(t, alice, "accept="+url.QueryEscape("image/*,application/pdf"), 2)); titles(got) != "Beach.png | Lease.pdf" {
		t.Fatalf("pictures and pdfs: %s", titles(got))
	}
	attachFor(t, alice, "accept=video/*", 0)
	attachFor(t, alice, "kind=folder", 0)

	// With words: what the app's search finds, files only.
	if got := titles(rows(t, attachFor(t, alice, "q=electricity", 2))); !strings.Contains(got, "Tax return 2026.txt") || !strings.Contains(got, "plan.md") {
		t.Fatalf("by words: %s", got)
	}
	attachFor(t, alice, "q=diary", 0)
	attachFor(t, alice, "q=Papers&accept=image/*", 0)

	// A page at a time: the cursor walks the whole list once.
	var walked []string
	cursor := ""
	for i := 0; i < 10; i++ {
		_, out := alice.do("GET", core.AttachPath+"?limit=1&cursor="+cursor, nil)
		got := rows(t, out)
		if len(got) != 1 {
			t.Fatalf("page %d: %s", i, titles(got))
		}
		walked = append(walked, got[0]["title"].(string))
		next, _ := out["next"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	if strings.Join(walked, " | ") != titles(list) {
		t.Fatalf("walked %v, want %s", walked, titles(list))
	}
	if _, out := alice.do("GET", core.AttachPath+"?limit=3", nil); out["next"] != "3" || len(rows(t, out)) != 3 {
		t.Fatalf("first page of 3: %v", out)
	}
	if _, out := alice.do("GET", core.AttachPath+"?limit=3&cursor=3", nil); out["next"] != nil || len(rows(t, out)) != 1 {
		t.Fatalf("last page: %v", out)
	}
	if _, out := alice.do("GET", core.AttachPath+"?cursor=nonsense", nil); len(rows(t, out)) != 0 {
		t.Fatalf("a bad cursor: %v", out)
	}

	// The picture's thumbnail is hers; Bob gets nothing for her id.
	id := beach["id"].(string)
	w, _ := alice.do("GET", core.AttachPath+"/"+id+"/thumb", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || w.Body.Len() == 0 || w.Body.Len() > 2<<20 {
		t.Fatalf("thumb: %d %s (%d bytes)", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}
	if w, _ := bob.do("GET", core.AttachPath+"/"+id+"/thumb", nil); w.Code != 404 {
		t.Fatalf("bob gets her thumb: %d", w.Code)
	}
	if w, _ := alice.do("GET", core.AttachPath+"/"+lease["id"].(string)+"/thumb", nil); w.Code != 404 {
		t.Fatalf("a pdf has no thumb: %d", w.Code)
	}

	// The address opens the file for her only, and follows a rename.
	if w, it := alice.do("GET", "/api/v1/items/"+id, nil); w.Code != 200 || it["space"] != "home" || it["path"] != "/Pictures/Beach.png" || it["kind"] != "file" {
		t.Fatalf("her item: %d %v", w.Code, it)
	}
	if w, _ := bob.do("GET", "/api/v1/items/"+id, nil); w.Code != 404 {
		t.Fatalf("bob opens her item: %d", w.Code)
	}
	if w, _ := alice.do("POST", "/api/v1/fs/rename", map[string]any{"space": "home", "path": "/Pictures/Beach.png", "name": "Sea.png"}); w.Code != 200 {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	if w, it := alice.do("GET", "/api/v1/items/"+id, nil); w.Code != 200 || it["path"] != "/Pictures/Sea.png" {
		t.Fatalf("after the rename: %d %v", w.Code, it)
	}
	if w, _ := alice.do("POST", "/api/v1/fs/move", map[string]any{"space": "home", "paths": []string{"/Pictures"}, "to_space": "home", "to_path": "/Papers"}); w.Code != 200 {
		t.Fatalf("move: %d %s", w.Code, w.Body.String())
	}
	if w, it := alice.do("GET", "/api/v1/items/"+id, nil); w.Code != 200 || it["path"] != "/Papers/Pictures/Sea.png" {
		t.Fatalf("after the move: %d %v", w.Code, it)
	}

	// The shared file has Alice's id under the share; Bob's own id for it is another.
	planID := byTitle["plan.md"]["id"].(string)
	if _, it := alice.do("GET", "/api/v1/items/"+planID, nil); it["space"] != share || it["path"] != "/plan.md" {
		t.Fatalf("the shared item: %v", it)
	}
	if w, _ := bob.do("GET", "/api/v1/items/"+planID, nil); w.Code != 404 {
		t.Fatalf("bob opens alice's id: %d", w.Code)
	}

	// "Copy link" and the lookup the Linked from list uses.
	if _, it := alice.do("GET", "/api/v1/items?space=home&path=/Papers", nil); jsonNum(it["id"]) != "0" {
		t.Fatalf("a folder nothing points to: %v", it)
	}
	w, made := alice.do("POST", "/api/v1/items", map[string]any{"space": "home", "path": "/Papers"})
	if w.Code != 200 || made["kind"] != "folder" || made["url"] != "/folder/"+jsonNum(made["id"]) {
		t.Fatalf("copy link: %d %v", w.Code, made)
	}
	if _, it := alice.do("GET", "/api/v1/items?space=home&path=/Papers", nil); jsonNum(it["id"]) != jsonNum(made["id"]) {
		t.Fatalf("lookup after: %v", it)
	}
	if w, _ := bob.do("POST", "/api/v1/items", map[string]any{"space": "home", "path": "/Papers"}); w.Code != 404 {
		t.Fatalf("bob makes an id for a path he has not got: %d", w.Code)
	}
	_ = s
}

// The picker's pick token opens the list and the thumbnails, nothing else;
// "Linked from" is for the signed-in person only.
func TestPocketAttachLinkTokens(t *testing.T) {
	s, alice, _, _ := attachPeople(t)
	withCapCore(t, s)
	tok := func(name string) *client { return &client{t: t, h: alice.h, token: name} }
	_, out := alice.do("GET", core.AttachPath+"?accept=image/*", nil)
	id := rows(t, out)[0]["id"].(string)
	for _, c := range []struct {
		tok, method, path string
		want              int
	}{
		{"pcx_alice_attach", "GET", core.AttachPath, 200},
		{"pcx_alice_attach", "GET", core.AttachPath + "/" + id + "/thumb", 200},
		{"pcx_alice_attach", "GET", core.SearchPath + "?q=electricity", 403},
		{"pcx_alice_attach", "GET", core.WidgetPath, 403},
		{"pcx_alice_attach", "GET", core.BacklinksPath + "?kind=file&id=" + id, 403},
		{"pcx_alice_attach", "GET", "/api/v1/items/" + id, 403},
		{"pcx_alice_attach", "GET", "/api/v1/fs/list?space=home&path=/", 403},
		{"pcx_alice_attach", "GET", "/api/v1/fs/raw?space=home&path=/Papers/Lease.pdf", 403},
		{"pcx_alice_attach", "GET", "/api/v1/fs/thumb?space=home&path=/Pictures/Beach.png", 403},
		{"pcx_alice_attach", "PROPFIND", "/dav/", 403},
		{"pcx_alice_search", "GET", core.AttachPath, 403},
		{"pcx_alice_search", "GET", core.AttachPath + "/" + id + "/thumb", 403},
		{"pcx_alice_read", "GET", core.AttachPath, 403},
		{"pcx_alice_widget", "GET", core.AttachPath, 403},
		{"", "GET", core.AttachPath, 401},
		{"", "GET", core.AttachPath + "/" + id + "/thumb", 401},
		{"", "GET", core.BacklinksPath + "?kind=file&id=" + id, 401},
	} {
		if w, _ := tok(c.tok).do(c.method, c.path, nil); w.Code != c.want {
			t.Errorf("%s %s with %q: %d, want %d", c.method, c.path, c.tok, w.Code, c.want)
		}
	}
	for _, m := range []string{"POST", "PUT", "DELETE"} {
		if w, _ := tok("pcx_alice_attach").do(m, core.AttachPath, nil); w.Code == 200 {
			t.Errorf("%s with the pick token: %d", m, w.Code)
		}
	}
	// through the pick token the list is hers: no private notes of Bob's
	_, out = tok("pcx_alice_attach").do("GET", core.AttachPath, nil)
	if got := titles(rows(t, out)); len(rows(t, out)) != 4 || strings.Contains(got, "diary") {
		t.Fatalf("through the pick token: %s", got)
	}
	// Linked from answers the signed-in person (an empty list from this Core)
	if w, out := alice.do("GET", core.BacklinksPath+"?kind=file&id="+id, nil); w.Code != 200 || len(rows(t, out)) != 0 {
		t.Fatalf("backlinks: %d %v", w.Code, out)
	}
}

// The manifest carries the picker and the kinds of item with their addresses.
func TestManifestAttach(t *testing.T) {
	s, _ := testServer(t)
	fc := withCapCore(t, s)
	s.cfg.CoreRegistrationKey = "key"
	if err := s.registerWithCore(t.Context()); err != nil {
		t.Fatal(err)
	}
	fc.mu.Lock()
	m := fc.manifest
	fc.mu.Unlock()
	if a, _ := m["attach"].(map[string]any); a == nil || a["what"] != "Your files" || jsonNum(a["kinds"]) != `["file"]` {
		t.Fatalf("attach: %v", m["attach"])
	}
	if got := jsonNum(m["entities"]); got != `[{"kind":"file","name":"File","path":"/file/{id}"},{"kind":"folder","name":"Folder","path":"/folder/{id}"}]` {
		t.Fatalf("entities: %s", got)
	}
	found := false
	for _, o := range m["offers"].([]any) {
		found = found || o.(map[string]any)["scope"] == core.ScopeAttach
	}
	if !found {
		t.Fatalf("no pocket:attach offer: %v", m["offers"])
	}
}
