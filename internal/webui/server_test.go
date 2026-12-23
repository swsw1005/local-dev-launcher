package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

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
