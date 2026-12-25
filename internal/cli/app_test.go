package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/swsw1005/local-dev-launcher/internal/gitignore"
	"github.com/swsw1005/local-dev-launcher/internal/process"
	"github.com/swsw1005/local-dev-launcher/internal/profile"
	"github.com/swsw1005/local-dev-launcher/internal/state"
)

type stubGit struct{ status gitignore.Status }

func (s stubGit) InsideWorkTree(context.Context, string) (bool, error) {
	return s.status.InRepository, nil
}

func TestBrokenProfileSuggestsReplacementAndRebaseRequiresConfirmation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"vite","develop":"vite"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.initialize(context.Background(), root, true); err != nil {
		t.Fatal(err)
	}
	profilePath := filepath.Join(root, ".ldr", "profiles", "frontend.toml")
	if err := profile.Save(profilePath, profile.Profile{Version: profile.Version, Name: "frontend", Extends: "node.root.deev", Env: map[string]string{"TOKEN": "secret"}}); err != nil {
		t.Fatal(err)
	}
	if err := app.Run(context.Background(), []string{"profile", "show", "frontend"}, root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Status: BROKEN") || !strings.Contains(out.String(), "node.root.dev") || strings.Contains(out.String(), "secret") {
		t.Fatalf("show output = %q", out.String())
	}
	out.Reset()
	if err := app.Run(context.Background(), []string{"profile", "rebase", "frontend", "node.root.dev"}, root); err == nil {
		t.Fatal("rebase without confirmation succeeded")
	}
	if err := app.Run(context.Background(), []string{"profile", "rebase", "frontend", "node.root.dev", "--yes"}, root); err != nil {
		t.Fatal(err)
	}
	loaded, err := profile.Load(profilePath)
	if err != nil || loaded.Extends != "node.root.dev" || loaded.Env["TOKEN"] != "secret" {
		t.Fatalf("rebased profile = %#v, err=%v", loaded, err)
	}
}

func TestRunJSONCapturesOutputAndExitCode(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"ignored"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(t.TempDir(), "runtimes")
	bin := filepath.Join(store, "node", "24", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"node", "npm"} {
		contents := "#!/bin/sh\nprintf 'stdout-value\\n'\nprintf 'stderr-value\\n' >&2\nexit 7\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(contents), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LDR_RUNTIME_HOME", store)
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	err := app.Run(context.Background(), []string{"run", "node.root.dev", "--json"}, root)
	if err == nil || !strings.Contains(err.Error(), "exit status 7") {
		t.Fatalf("run error = %v", err)
	}
	var result runResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("JSON output %q: %v", out.String(), err)
	}
	if result.TaskID != "node.root.dev" || result.Stdout != "stdout-value\n" || result.Stderr != "stderr-value\n" || result.ExitCode != 7 || result.Error == "" {
		t.Fatalf("result = %#v", result)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr leaked outside JSON: %s", errOut.String())
	}
}
func (s stubGit) IsIgnored(context.Context, string, string) (bool, error) {
	return s.status.Ignored, nil
}

func TestInitCreatesLayoutAndWarnsForUnignoredGitState(t *testing.T) {
	root := t.TempDir()
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{status: gitignore.Status{InRepository: true}}, findRoot: func(string) (string, error) { return root, nil }}

	if err := app.Run(context.Background(), []string{"init", "--yes"}, root); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{".ldr/cache", ".ldr/profiles", ".ldr/state"} {
		if info, err := os.Stat(filepath.Join(root, relative)); err != nil || !info.IsDir() {
			t.Fatalf("missing %s: %v", relative, err)
		}
	}
	if !strings.Contains(errOut.String(), "WARNING: .ldr/ is not ignored") || !strings.Contains(errOut.String(), "경고: .ldr/ 디렉터리가 Git에서 무시되지 않습니다") {
		t.Fatalf("warning = %q", errOut.String())
	}
}

func TestNoArgumentsInitializesWithoutBlocking(t *testing.T) {
	root := t.TempDir()
	var out, errOut bytes.Buffer
	app := New(strings.NewReader(""), &out, &errOut)
	if err := app.Run(context.Background(), nil, root); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(root, ".ldr", "cache")); err != nil || !info.IsDir() {
		t.Fatalf(".ldr/cache missing: %v", err)
	}
}

func TestExistingStateDoesNotPrintAStatusLine(t *testing.T) {
	root := t.TempDir()
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }}

	if err := app.Run(context.Background(), nil, root); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := app.Run(context.Background(), nil, root); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("output = %q, want no state status", out.String())
	}
}

func TestHelpAndVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	app := New(strings.NewReader(""), &out, &errOut)
	if err := app.Run(context.Background(), []string{"--help"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Usage:") || !strings.Contains(out.String(), "AI agents and scripts:") || !strings.Contains(out.String(), "ldr list --json") {
		t.Fatalf("help = %q", out.String())
	}
	out.Reset()
	if err := app.Run(context.Background(), []string{"-v"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "ldr "+Version+"\n"; got != want {
		t.Fatalf("version = %q, want %q", got, want)
	}
}

func TestParseInstallArgs(t *testing.T) {
	request, choose, err := parseInstallArgs([]string{"java", "21"})
	if err != nil || choose || request.Runtime != "java" || request.Version != "21" {
		t.Fatalf("java request = %#v, choose=%v, err=%v", request, choose, err)
	}
	request, choose, err = parseInstallArgs([]string{"node", "--lts"})
	if err != nil || choose || !request.LTS || request.Runtime != "node" {
		t.Fatalf("node LTS request = %#v, choose=%v, err=%v", request, choose, err)
	}
	_, choose, err = parseInstallArgs([]string{"go"})
	if err != nil || !choose {
		t.Fatalf("Go without a family should prompt: choose=%v, err=%v", choose, err)
	}
	request, choose, err = parseInstallArgs([]string{"go", "latest"})
	if err != nil || choose || request.Version != "" || request.Runtime != "go" {
		t.Fatalf("Go latest request = %#v, choose=%v, err=%v", request, choose, err)
	}
	request, choose, err = parseInstallArgs([]string{"go", "1.26.3"})
	if err != nil || choose || request.Version != "1.26.3" {
		t.Fatalf("Go exact request = %#v, choose=%v, err=%v", request, choose, err)
	}
}

func TestRuntimeHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	app := New(strings.NewReader(""), &out, &errOut)
	if err := app.Run(context.Background(), []string{"runtime", "--help"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "runtime use") {
		t.Fatalf("help = %q", out.String())
	}
	if !strings.Contains(out.String(), "runtime search") {
		t.Fatalf("runtime search help = %q", out.String())
	}
}

func TestInitShellHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	app := New(strings.NewReader(""), &out, &errOut)
	if err := app.Run(context.Background(), []string{"init-shell", "--help"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "shared shell paths") {
		t.Fatalf("help = %q", out.String())
	}
}

func TestListOutputsDiscoveredTasksAsJSON(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.Run(context.Background(), []string{"list", "--json"}, root); err != nil {
		t.Fatal(err)
	}
	var tasks []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out.Bytes(), &tasks); err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].ID != "node.root.dev" {
		t.Fatalf("tasks = %#v", tasks)
	}
}

func TestListSearchOutputsRankedJSON(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.Run(context.Background(), []string{"list", "--search", "dev", "--json"}, root); err != nil {
		t.Fatal(err)
	}
	var matches []struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	if err := json.Unmarshal(out.Bytes(), &matches); err != nil || len(matches) != 1 || matches[0].Task.ID != "node.root.dev" {
		t.Fatalf("matches = %#v, err=%v", matches, err)
	}
}

func TestAliasCreateAndList(t *testing.T) {
	root := t.TempDir()
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.Run(context.Background(), []string{"alias", "api", "gradle.api.bootRun"}, root); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := app.Run(context.Background(), []string{"alias"}, root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "api\tgradle.api.bootRun") {
		t.Fatalf("aliases = %q", out.String())
	}
}

func TestRecentTasksAreListedInExecutionOrder(t *testing.T) {
	root := t.TempDir()
	layout := state.NewLayout(root)
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON(filepath.Join(layout.State, "recent.json"), []string{"node.root.test", "node.root.dev"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"vite","test":"vitest"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.Run(context.Background(), []string{"list", "--recent", "--json"}, root); err != nil {
		t.Fatal(err)
	}
	var tasks []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out.Bytes(), &tasks); err != nil || len(tasks) != 2 || tasks[0].ID != "node.root.test" {
		t.Fatalf("tasks = %#v, err=%v", tasks, err)
	}
}

func TestPSOutputsReconciledJSON(t *testing.T) {
	root := t.TempDir()
	layout := state.NewLayout(root)
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	record := process.Record{ID: "stale", TaskID: "node.root.dev", PID: 999999, StartedAt: time.Now().Add(-time.Minute), LogPath: filepath.Join(layout.State, "stale.log"), Status: "RUNNING"}
	if err := state.WriteJSON(filepath.Join(layout.State, "processes.json"), []process.Record{record}); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.Run(context.Background(), []string{"ps", "--json"}, root); err != nil {
		t.Fatal(err)
	}
	var records []process.Record
	if err := json.Unmarshal(out.Bytes(), &records); err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Status != "ORPHANED" {
		t.Fatalf("records = %#v", records)
	}
}

func TestCleanupListsOrphanedProcessesWithoutConfirmation(t *testing.T) {
	root := t.TempDir()
	layout := state.NewLayout(root)
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	record := process.Record{ID: "stale", TaskID: "node.root.dev", PID: 999999, StartedAt: time.Now().Add(-time.Minute), LogPath: filepath.Join(layout.State, "stale.log"), Status: "RUNNING"}
	if err := state.WriteJSON(filepath.Join(layout.State, "processes.json"), []process.Record{record}); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.Run(context.Background(), []string{"cleanup"}, root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "nothing terminated") || !strings.Contains(out.String(), "ldr cleanup --yes") {
		t.Fatalf("output = %q", out.String())
	}
	if got := process.New(layout).List()[0].Status; got != "ORPHANED" {
		t.Fatalf("status = %q, want ORPHANED", got)
	}
}

func TestDoctorOutputsJSONWithoutCreatingState(t *testing.T) {
	root := t.TempDir()
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.Run(context.Background(), []string{"doctor", "--json"}, root); err != nil {
		t.Fatal(err)
	}
	var checks []doctorCheck
	if err := json.Unmarshal(out.Bytes(), &checks); err != nil {
		t.Fatal(err)
	}
	if len(checks) == 0 || checks[0].Name != "project-config" {
		t.Fatalf("checks = %#v", checks)
	}
	if _, err := os.Stat(filepath.Join(root, ".ldr")); !os.IsNotExist(err) {
		t.Fatalf("doctor created state directory: %v", err)
	}
}

func TestDoctorFixAgentGuidanceCreatesGlobalGuideAndLinks(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}

	if err := app.Run(context.Background(), []string{"doctor", "--fix-agent-guidance", "--json"}, root); err != nil {
		t.Fatal(err)
	}
	var checks []doctorCheck
	if err := json.Unmarshal(out.Bytes(), &checks); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range checks {
		if c.Name == "agent-guidance" && c.Status == "ERROR" {
			t.Fatalf("unexpected agent-guidance error: %+v", c)
		}
		if c.Name == "agent-guidance" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no agent-guidance checks in %+v", checks)
	}
	guidePath := filepath.Join(home, ".ldr", "ldr_runtime_guide.md")
	if _, err := os.Stat(guidePath); err != nil {
		t.Fatalf("guide not created: %v", err)
	}
	claudePath := filepath.Join(home, ".claude", "CLAUDE.md")
	content, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("Claude Code link not created: %v", err)
	}
	if !strings.Contains(string(content), "ldr:runtime-guide-link:v1") {
		t.Fatalf("Claude Code file missing link marker: %q", content)
	}
}

func TestDoctorForceAgentGuidanceRepairsDamagedBlock(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	guidePath := filepath.Join(home, ".ldr", "ldr_runtime_guide.md")
	if err := os.MkdirAll(filepath.Dir(guidePath), 0o755); err != nil {
		t.Fatal(err)
	}
	damaged := "keep-before\n<!-- ldr:runtime-guide:v1 -->\nstale\n<!-- /ldr:runtime-guide -->\nkeep-after\n"
	if err := os.WriteFile(guidePath, []byte(damaged), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}

	if err := app.Run(context.Background(), []string{"doctor", "--force-agent-guidance", "--json"}, root); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(guidePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(content), "keep-before\n") || !strings.HasSuffix(string(content), "keep-after\n") {
		t.Fatalf("surrounding content not preserved: %q", content)
	}
	if strings.Contains(string(content), "stale") {
		t.Fatalf("stale content not repaired: %q", content)
	}
}

func TestRunReportsMissingTask(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	err := app.Run(context.Background(), []string{"run", "node.root.missing"}, root)
	if err == nil || !strings.Contains(err.Error(), "was not found") {
		t.Fatalf("error = %v", err)
	}
}

func TestRunJSONEncodesTaskResolutionFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	err := app.Run(context.Background(), []string{"run", "node.root.missing", "--json"}, root)
	if err == nil || !strings.Contains(err.Error(), "was not found") {
		t.Fatalf("run error = %v", err)
	}
	var result runResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("JSON output %q: %v", out.String(), err)
	}
	if result.TaskID != "node.root.missing" || result.ExitCode != 1 || result.Error == "" {
		t.Fatalf("result = %#v", result)
	}
}

func TestProfileCloneAndList(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	app := App{out: &out, errOut: &errOut, git: stubGit{}, findRoot: func(string) (string, error) { return root, nil }, version: Version}
	if err := app.Run(context.Background(), []string{"profile", "clone", "node.root.dev", "frontend-local"}, root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Created profile") {
		t.Fatalf("output = %q", out.String())
	}
	out.Reset()
	if err := app.Run(context.Background(), []string{"profile", "list"}, root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "frontend-local\tnode.root.dev\tREADY") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestHelpOpensGuideOnlyForInteractiveShortHelp(t *testing.T) {
	for _, tc := range []struct {
		name                string
		args                []string
		inputTTY, outputTTY bool
		wantCalls           int
	}{
		{"interactive short help", []string{"-h"}, true, true, 1},
		{"piped help", []string{"-h"}, true, false, 0},
		{"noninteractive help", []string{"-h"}, false, true, 0},
		{"long help", []string{"--help"}, true, true, 0},
		{"explicit guide", []string{"help", "--web"}, false, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			app := New(strings.NewReader(""), &out, &errOut)
			app.terminal = tc.inputTTY
			app.outputTerminal = tc.outputTTY
			calls := 0
			app.openGuide = func() (string, error) { calls++; return "/tmp/guide.html", nil }
			if err := app.Run(context.Background(), tc.args, t.TempDir()); err != nil {
				t.Fatal(err)
			}
			if calls != tc.wantCalls {
				t.Fatalf("opened guide %d times, want %d", calls, tc.wantCalls)
			}
			if tc.args[0] == "-h" && !strings.Contains(out.String(), "AI agents and scripts:") {
				t.Fatal("missing text help")
			}
		})
	}
}

func TestInteractiveHelpStillSucceedsWhenGuideCannotOpen(t *testing.T) {
	var out, errOut bytes.Buffer
	app := New(strings.NewReader(""), &out, &errOut)
	app.terminal = true
	app.outputTerminal = true
	app.openGuide = func() (string, error) { return "/tmp/guide.html", errors.New("browser unavailable") }
	if err := app.Run(context.Background(), []string{"-h"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "/tmp/guide.html") || !strings.Contains(errOut.String(), "browser unavailable") {
		t.Fatalf("out %q, err %q", out.String(), errOut.String())
	}
}
