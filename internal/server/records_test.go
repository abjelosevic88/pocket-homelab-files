package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
)

// withRecordsCore is a fake Pocket Core that vouches for link tokens
// pcx_<name>_<rec|exp>: pocket:records or move:export, acting for
// <name>@example.com.
func withRecordsCore(t *testing.T, s *Server) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/introspect" {
			_ = json.NewEncoder(w).Encode(map[string]any{})
			return
		}
		var in struct{ Token string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		parts := strings.Split(in.Token, "_")
		scope := ""
		if len(parts) == 3 {
			scope = map[string]string{"rec": core.ScopeRecords, "exp": core.ScopeMoveExport}[parts[2]]
		}
		if scope == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"active": false})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"active": true, "kind": "delegated", "scope": scope, "audience": "files", "iss": "https://core.test",
			"exp":  time.Now().Add(time.Hour).Unix(),
			"user": map[string]any{"sub": "sub-" + parts[1], "email": parts[1] + "@example.com", "name": parts[1]},
		})
	}))
	t.Cleanup(fake.Close)
	s.core = core.New(fake.URL, core.Options{DB: s.store.DB})
}

// The contract Pocket Insights reads: the person's own files' metadata, the
// listed fields only, never contents, disk paths or share links.
func TestRecordsContract(t *testing.T) {
	s, h := testServer(t)
	withRecordsCore(t, s)
	alice := newPerson(t, s, h, "alice@example.com", "admin")
	bob := newPerson(t, s, h, "bob@example.com", "member")
	const secret = "SECRET-BYTES refund 4711 for the electricity rebate"
	upload(t, alice, "home", "/Papers/2026", "Tax return 2026.pdf", secret)
	upload(t, alice, "home", "/", "todo.txt", "SECRET-TOP buy milk")
	upload(t, alice, "home", "/Holiday", "beach.jpg", "SECRET-JPEG not really a photo")
	upload(t, alice, "home", "/", ".hidden", "SECRET-HIDDEN")
	upload(t, bob, "home", "/Bob", "bobs-only.txt", "SECRET-BOB")
	if w, _ := alice.do("PUT", "/api/v1/shares/path", map[string]any{"path": "/Holiday", "members": []map[string]any{{"user_id": 2, "perm": "view"}}}); w.Code != 200 {
		t.Fatalf("share: %d %s", w.Code, w.Body.String())
	}
	w, send := alice.do("POST", "/api/v1/sends", map[string]any{"kind": "live", "live": map[string]any{"space": "home", "paths": []string{"/todo.txt"}}})
	if w.Code != 201 || send["id"] == nil || send["id"] == "" {
		t.Fatalf("live link: %d %s", w.Code, w.Body.String())
	}
	sendID := send["id"].(string)

	// as Alice, through a pocket:records link
	rec := &client{t: t, h: h, token: "pcx_alice_rec"}
	w, _ = rec.do("GET", core.RecordsPath, nil)
	if w.Code != 200 {
		t.Fatalf("records: %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	var out core.RecordList
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Format != "pocket-records/1" || !out.Filtered || !out.Full || out.Meta["schema_version"] != "1" || out.Meta["app"] != "pocket-files" ||
		!strings.Contains(out.Meta["window"].(string), "50000") {
		t.Fatalf("answer: %+v", out)
	}
	if len(out.Changes) != 3 {
		t.Fatalf("want alice's 3 files (no hidden file, nothing of bob's): %s", body)
	}
	byName := map[string]map[string]any{}
	paths := map[string]bool{}
	for _, c := range out.Changes {
		if c.Kind != "file" || c.Op != "upsert" {
			t.Fatalf("entry %+v", c)
		}
		m := c.Record.(map[string]any)
		byName[m["name"].(string)] = m
		for _, p := range core.RecordPaths(m) {
			paths[p] = true
		}
	}
	for _, f := range records.Contract()["file"] {
		if !paths[f] {
			t.Errorf("listed field %q is in no record", f)
		}
	}
	tax := byName["Tax return 2026.pdf"]
	if tax == nil || tax["folder"] != "/Papers/2026" || tax["mime"] != "application/pdf" || tax["size"] != float64(len(secret)) || tax["shared"] != false {
		t.Fatalf("tax return: %v", tax)
	}
	if mod, err := time.Parse(time.RFC3339, tax["modified_at"].(string)); err != nil || time.Since(mod) > time.Minute {
		t.Fatalf("modified_at: %v", tax["modified_at"])
	}
	if _, err := time.Parse(time.RFC3339, tax["created_at"].(string)); err != nil {
		t.Fatalf("created_at: %v", tax["created_at"])
	}
	if byName["beach.jpg"]["shared"] != true || byName["beach.jpg"]["folder"] != "/Holiday" || byName["todo.txt"]["shared"] != true || byName["todo.txt"]["folder"] != "/" {
		t.Fatalf("shared: %v", byName)
	}
	// the id is the file's own address (pocket://files/file/<id>), the same each time
	if got := s.store.ItemID(t.Context(), 1, "home", "/Papers/2026/Tax return 2026.pdf"); got == 0 || tax["id"] != float64(got) {
		t.Fatalf("id %v, item id %d", tax["id"], got)
	}
	w2, _ := rec.do("GET", core.RecordsPath, nil)
	var again core.RecordList
	_ = json.Unmarshal(w2.Body.Bytes(), &again)
	if len(again.Changes) != 3 || again.Changes[0].ID != out.Changes[0].ID {
		t.Fatalf("ids moved: %s", w2.Body.String())
	}
	// never the contents, a share link, the disk, the hidden file or bob's
	for _, bad := range []string{"SECRET", "electricity", sendID, s.cfg.FilesDir, s.cfg.DataDir, "/store/", ".hidden", "bobs-only", "/Bob", "bob@example.com"} {
		if strings.Contains(body, bad) {
			t.Errorf("the answer carries %q: %s", bad, body)
		}
	}
	if _, err := os.Stat(s.cfg.FilesDir); err != nil {
		t.Fatal(err)
	}

	// Bob sees only his own
	w, _ = (&client{t: t, h: h, token: "pcx_bob_rec"}).do("GET", core.RecordsPath, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "bobs-only.txt") || strings.Contains(w.Body.String(), "Tax return") {
		t.Fatalf("bob: %d %s", w.Code, w.Body.String())
	}
	// the bound: only the most recently changed files
	defer func(n int) { recordsMaxFiles = n }(recordsMaxFiles)
	recordsMaxFiles = 2
	w, _ = rec.do("GET", core.RecordsPath, nil)
	var capped core.RecordList
	_ = json.Unmarshal(w.Body.Bytes(), &capped)
	if len(capped.Changes) != 2 || !strings.Contains(capped.Meta["window"].(string), "the 2 most recently") {
		t.Fatalf("capped: %s", w.Body.String())
	}
}

// pocket:records reaches the records route (GET) and nothing else; move:export
// does not reach it.
func TestRecordsLinkScopes(t *testing.T) {
	s, h := testServer(t)
	withRecordsCore(t, s)
	alice := newPerson(t, s, h, "alice@example.com", "admin")
	upload(t, alice, "home", "/", "a.txt", "hello")
	rec := &client{t: t, h: h, token: "pcx_alice_rec"}
	exp := &client{t: t, h: h, token: "pcx_alice_exp"}
	if w, _ := rec.do("GET", core.RecordsPath, nil); w.Code != 200 {
		t.Fatalf("records with pocket:records: %d", w.Code)
	}
	if w, _ := exp.do("GET", "/api/v1/export.zip", nil); w.Code != 200 {
		t.Fatalf("export with move:export: %d", w.Code)
	}
	for _, c := range []struct {
		c            *client
		method, path string
	}{
		{rec, "GET", "/api/v1/export.zip"},
		{rec, "GET", core.PortablePath},
		{rec, "POST", core.RecordsPath},
		{rec, "GET", "/api/v1/fs/list?space=home&path=/"},
		{rec, "GET", "/api/v1/fs/raw?space=home&path=/a.txt"},
		{rec, "GET", "/api/v1/sends"},
		{rec, "GET", "/api/v1/shares"},
		{rec, "PROPFIND", "/dav/"},
		{exp, "GET", core.RecordsPath},
	} {
		// 403, or 405 for a method the route does not take at all
		if w, _ := c.c.do(c.method, c.path, nil); w.Code != http.StatusForbidden && !(c.method == "POST" && w.Code == http.StatusMethodNotAllowed) {
			t.Errorf("%s %s with %s: %d, want 403", c.method, c.path, c.c.token, w.Code)
		}
	}
}

// The manifest offers the pocket:records link.
func TestManifestRecords(t *testing.T) {
	s, _ := testServer(t)
	fc := withCapCore(t, s)
	s.cfg.CoreRegistrationKey = "key"
	if err := s.registerWithCore(t.Context()); err != nil {
		t.Fatal(err)
	}
	fc.mu.Lock()
	m := fc.manifest
	fc.mu.Unlock()
	found := false
	for _, o := range m["offers"].([]any) {
		found = found || o.(map[string]any)["scope"] == core.ScopeRecords
	}
	if !found {
		t.Fatalf("no pocket:records offer: %v", m["offers"])
	}
}
