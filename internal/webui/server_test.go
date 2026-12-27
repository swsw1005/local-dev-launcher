package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/swsw1005/local-dev-launcher/internal/domain"
	"github.com/swsw1005/local-dev-launcher/internal/profile"
	"github.com/swsw1005/local-dev-launcher/internal/state"
)

func TestProfileEditorSecurityAndSave(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Makefile"), []byte("serve:\n\t@echo hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := state.NewLayout(root).Ensure(); err != nil {
		t.Fatal(err)
	}
	s := &server{root: root, host: "127.0.0.1:1234", token: "test-secret"}
	request := func(method, path, token, origin string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var b bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&b).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		r := httptest.NewRequest(method, "http://"+s.host+path, &b)
		r.Header.Set("X-LDR-Token", token)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if got := request("GET", "/api/data", "", "", nil).Code; got != http.StatusForbidden {
		t.Fatalf("unauthorized: %d", got)
	}
	if got := request("GET", "/api/data", s.token, "http://evil.test", nil).Code; got != http.StatusForbidden {
		t.Fatalf("cross origin: %d", got)
	}
	w := request("GET", "/api/data", s.token, "", nil)
	if w.Code != 200 {
		t.Fatalf("data: %d %s", w.Code, w.Body.String())
	}
	var data struct {
		Tasks []struct {
			ID string `json:"id"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || len(data.Tasks) == 0 {
		t.Fatalf("tasks: %s %v", w.Body.String(), err)
	}
	conflict := profile.Profile{Version: profile.Version, Name: data.Tasks[0].ID, Extends: data.Tasks[0].ID}
	if got := request("POST", "/api/profile", s.token, "", saveRequest{Profile: conflict, New: true}).Code; got != http.StatusConflict {
		t.Fatalf("task name conflict: %d", got)
	}
	if err := state.WriteJSON(filepath.Join(state.NewLayout(root).State, "aliases.json"), map[string]string{"shortcut": data.Tasks[0].ID}); err != nil {
		t.Fatal(err)
	}
	conflict.Name = "shortcut"
	if got := request("POST", "/api/profile", s.token, "", saveRequest{Profile: conflict, New: true}).Code; got != http.StatusConflict {
		t.Fatalf("alias name conflict: %d", got)
	}
	p := profile.Profile{Version: profile.Version, Name: "local", Extends: data.Tasks[0].ID, Env: map[string]string{"MODE": "dev"}, AppendArgs: []string{"--debug"}}
	w = request("POST", "/api/profile", s.token, "", saveRequest{Profile: p, New: true})
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var saved struct {
		Revision string `json:"revision"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &saved)
	loaded, err := profile.LoadByName(state.NewLayout(root).Profiles, "local")
	if err != nil || loaded.Env["MODE"] != "dev" {
		t.Fatalf("load: %#v %v", loaded, err)
	}
	p.Env["MODE"] = "prod"
	w = request("POST", "/api/profile", s.token, "", saveRequest{Profile: p, Revision: saved.Revision})
	if w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	w = request("POST", "/api/profile", s.token, "", saveRequest{Profile: p, Revision: saved.Revision})
	if w.Code != http.StatusConflict {
		t.Fatalf("stale update: %d", w.Code)
	}
	w = request("POST", "/api/profile", s.token, "", saveRequest{Profile: p, New: true})
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d", w.Code)
	}
	p.Name = "../escape"
	w = request("POST", "/api/profile", s.token, "", saveRequest{Profile: p, New: true})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid name: %d", w.Code)
	}
}

func TestSuggestedTasksUseOnlyDiscoveredCommonCommands(t *testing.T) {
	tasks := []domain.Task{
		{ID: "gradle.api.bootRun", Adapter: "gradle", Name: "bootRun"},
		{ID: "gradle.api.test", Adapter: "gradle", Name: "test"},
		{ID: "maven.api.spring-boot.run", Adapter: "maven", Name: "spring-boot:run"},
		{ID: "maven.api.test", Adapter: "maven", Name: "test"},
		{ID: "node.web.start", Adapter: "node", Name: "start"},
		{ID: "node.web.dev", Adapter: "node", Name: "dev"},
		{ID: "node.web.test", Adapter: "node", Name: "test"},
		{ID: "node.web.build", Adapter: "node", Name: "build"},
		{ID: "make.root.test", Adapter: "make", Name: "test"},
	}
	got := suggestedTasks(tasks)
	want := []string{"Spring Boot application", "Java tests", "Spring Boot application", "Java tests", "Node start", "Node development", "Node tests"}
	if len(got) != len(want) {
		t.Fatalf("got %d suggestions: %#v", len(got), got)
	}
	for i, label := range want {
		if got[i].Label != label || got[i].Task.ID != tasks[i].ID {
			t.Errorf("suggestion %d = %#v", i, got[i])
		}
	}
	if got := suggestedTasks(nil); len(got) != 0 {
		t.Fatalf("empty tasks: %#v", got)
	}
}

func TestConcurrentEditorsCannotOverwriteEachOther(t *testing.T) {
	root := t.TempDir()
	layout := state.NewLayout(root)
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Makefile"), []byte("serve:\n\t@echo hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p := profile.Profile{Version: profile.Version, Name: "local", Extends: "make.root.serve"}
	path := filepath.Join(layout.Profiles, "local.toml")
	if err := profile.Save(path, p); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rev := revision(contents)
	servers := []*server{{root: root, host: "127.0.0.1:1234", token: "secret"}, {root: root, host: "127.0.0.1:1234", token: "secret"}}
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range servers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			q := p
			q.Env = map[string]string{"VALUE": string(rune('A' + i))}
			body, _ := json.Marshal(saveRequest{Profile: q, Revision: rev})
			req := httptest.NewRequest("POST", "http://127.0.0.1:1234/api/profile", bytes.NewReader(body))
			req.Header.Set("X-LDR-Token", "secret")
			w := httptest.NewRecorder()
			servers[i].ServeHTTP(w, req)
			codes[i] = w.Code
		}(i)
	}
	wg.Wait()
	if !((codes[0] == 200 && codes[1] == 409) || (codes[0] == 409 && codes[1] == 200)) {
		t.Fatalf("concurrent save codes: %v", codes)
	}
}

func TestLoadEntriesUsesSingleSnapshot(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "local.toml")
	old := profile.Profile{Version: profile.Version, Name: "local", Extends: "make.root.serve", Env: map[string]string{"VALUE": "old"}}
	newer := old
	newer.Env = map[string]string{"VALUE": "new"}
	if err := profile.Save(path, old); err != nil {
		t.Fatal(err)
	}
	reads := 0
	var snapshot []byte
	entries, err := loadEntries(root, func(path string) ([]byte, error) {
		reads++
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		snapshot = append([]byte(nil), b...)
		if err := profile.Save(path, newer); err != nil {
			return nil, err
		}
		return b, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if reads != 1 || len(entries) != 1 || entries[0].Profile.Env["VALUE"] != "old" || entries[0].Revision != revision(snapshot) {
		t.Fatalf("reads=%d entries=%#v", reads, entries)
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if entries[0].Revision == revision(actual) {
		t.Fatal("expected stale snapshot to be detected")
	}
}
