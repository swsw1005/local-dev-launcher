// Package webui provides a local browser interface for execution profiles.
package webui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/swsw1005/local-dev-launcher/internal/discovery"
	"github.com/swsw1005/local-dev-launcher/internal/domain"
	"github.com/swsw1005/local-dev-launcher/internal/profile"
	"github.com/swsw1005/local-dev-launcher/internal/state"
)

//go:embed index.html app.js style.css
var assets embed.FS

type server struct {
	root, token, host string
	mu                sync.Mutex
}
type saveRequest struct {
	Profile  profile.Profile `json:"profile"`
	Revision string          `json:"revision"`
	New      bool            `json:"new"`
}

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Serve opens a loopback-only profile editor until the context is canceled.
func Serve(ctx context.Context, root string, out io.Writer) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return err
	}
	s := &server{root: root, token: hex.EncodeToString(secret), host: listener.Addr().String()}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second}
	address := "http://" + s.host + "/#" + s.token
	fmt.Fprintf(out, "LDR profile editor: %s\nPress Ctrl+C to stop.\n", address)
	openBrowser(address)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func openBrowser(address string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", address)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	if r.Host != s.host {
		http.Error(w, "invalid host", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-LDR-Token")), []byte(s.token)) != 1 || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+s.host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.api(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.URL.Path == "/favicon.ico" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if name != "index.html" && name != "app.js" && name != "style.css" {
		http.NotFound(w, r)
		return
	}
	b, err := assets.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch name {
	case "index.html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case "app.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case "style.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	}
	_, _ = w.Write(b)
}
func revision(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func (s *server) api(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	layout := state.NewLayout(s.root)
	switch {
	case r.URL.Path == "/api/data" && r.Method == http.MethodGet:
		result, err := discovery.LoadOrDiscover(s.root, layout, false)
		if err != nil {
			fail(500, err.Error())
			return
		}
		entries, err := loadEntries(layout.Profiles, os.ReadFile)
		if err != nil {
			fail(500, err.Error())
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]any{"project": filepath.Base(s.root), "tasks": result.Tasks, "profiles": entries, "suggestions": suggestedTasks(result.Tasks)})
	case r.URL.Path == "/api/profile" && r.Method == http.MethodPost:
		var req saveRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			fail(400, "Invalid request")
			return
		}
		p := req.Profile
		filename, err := profile.Filename(p.Name)
		if err != nil {
			fail(400, err.Error())
			return
		}
		if p.Version != profile.Version || p.Extends == "" {
			fail(400, "A base task is required")
			return
		}
		for key := range p.Env {
			if !envKey.MatchString(key) {
				fail(400, "Environment keys must be identifiers")
				return
			}
		}
		result, err := discovery.LoadOrDiscover(s.root, layout, false)
		if err != nil {
			fail(500, err.Error())
			return
		}
		aliases, aliasErr := state.ReadJSON[map[string]string](filepath.Join(layout.State, "aliases.json"))
		if aliasErr != nil && !errors.Is(aliasErr, os.ErrNotExist) {
			fail(500, "Cannot check existing aliases: "+aliasErr.Error())
			return
		}
		if _, exists := aliases[p.Name]; exists {
			fail(409, "Profile name conflicts with an existing alias")
			return
		}
		for _, t := range result.Tasks {
			if t.ID == p.Name {
				fail(409, "Profile name conflicts with an existing task ID")
				return
			}
		}
		found := false
		for _, t := range result.Tasks {
			if t.ID == p.Extends {
				found = true
				break
			}
		}
		if !found {
			fail(400, "Select an available base task")
			return
		}
		path := filepath.Join(layout.Profiles, filename)
		lockErr := profile.WithLock(path, func() error {
			info, err := os.Lstat(path)
			if err == nil {
				if !info.Mode().IsRegular() {
					fail(400, "Profile is not a regular file")
					return nil
				}
				if req.New {
					fail(409, "A profile with this name already exists")
					return nil
				}
				b, e := os.ReadFile(path)
				if e != nil {
					fail(500, e.Error())
					return nil
				}
				if revision(b) != req.Revision {
					fail(409, "Profile changed on disk. Reload before saving.")
					return nil
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				fail(500, err.Error())
				return nil
			} else if !req.New {
				fail(409, "Profile no longer exists")
				return nil
			}
			temp, err := os.CreateTemp(layout.Profiles, ".profile-*.tmp")
			if err != nil {
				fail(500, err.Error())
				return nil
			}
			tmp := temp.Name()
			_ = temp.Close()
			defer os.Remove(tmp)
			defer os.Remove(tmp + ".lock")
			if err = profile.Save(tmp, p); err == nil {
				if req.New {
					err = os.Link(tmp, path)
					if errors.Is(err, os.ErrExist) {
						fail(409, "A profile with this name already exists")
						return nil
					}
				} else {
					err = os.Rename(tmp, path)
				}
			}
			if err != nil {
				fail(500, err.Error())
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				fail(500, err.Error())
				return nil
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"revision": revision(b)})
			return nil
		})
		if lockErr != nil {
			fail(500, lockErr.Error())
			return
		}
	default:
		fail(404, "Not found")
	}
}

type suggestedTask struct {
	Task  domain.Task `json:"task"`
	Label string      `json:"label"`
}

// suggestedTasks recommends only commands actually discovered in the project.
func suggestedTasks(tasks []domain.Task) []suggestedTask {
	suggestions := make([]suggestedTask, 0)
	for _, task := range tasks {
		label := ""
		switch {
		case task.Adapter == "gradle" && task.Name == "bootRun", task.Adapter == "maven" && task.Name == "spring-boot:run":
			label = "Spring Boot application"
		case (task.Adapter == "gradle" || task.Adapter == "maven") && task.Name == "test":
			label = "Java tests"
		case task.Adapter == "node" && task.Name == "start":
			label = "Node start"
		case task.Adapter == "node" && task.Name == "dev":
			label = "Node development"
		case task.Adapter == "node" && task.Name == "test":
			label = "Node tests"
		}
		if label != "" {
			suggestions = append(suggestions, suggestedTask{Task: task, Label: label})
		}
	}
	return suggestions
}

// profileEntry binds parsed data to the revision of exactly the same bytes.
type profileEntry struct {
	Profile  profile.Profile `json:"profile"`
	Revision string          `json:"revision"`
}

func loadEntries(directory string, readFile func(string) ([]byte, error)) ([]profileEntry, error) {
	paths, err := filepath.Glob(filepath.Join(directory, "*.toml"))
	if err != nil {
		return nil, err
	}
	entries := make([]profileEntry, 0, len(paths))
	for _, path := range paths {
		b, err := readFile(path)
		if err != nil {
			return nil, err
		}
		p, err := profile.Parse(path, b)
		if err != nil {
			return nil, err
		}
		filename, err := profile.Filename(p.Name)
		if err != nil {
			return nil, err
		}
		if filename != filepath.Base(path) {
			return nil, fmt.Errorf("profile file %q declares a different name %q", filepath.Base(path), p.Name)
		}
		entries = append(entries, profileEntry{Profile: p, Revision: revision(b)})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Profile.Name < entries[j].Profile.Name })
	return entries, nil
}
