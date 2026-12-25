// Package guide writes and opens the embedded offline user guide.
package guide

import (
	"embed"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

//go:embed guide.html
var assets embed.FS

// Open installs the guide in the user cache and asks the system to open it.
// The returned path remains usable if opening the browser fails.
func Open() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("find user cache: %w", err)
	}
	path, err := write(cache)
	if err != nil {
		return "", err
	}
	urlPath := filepath.ToSlash(path)
	if runtime.GOOS == "windows" && len(urlPath) > 1 && urlPath[1] == ':' {
		urlPath = "/" + urlPath
	}
	location := (&url.URL{Scheme: "file", Path: urlPath}).String()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", location)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", location)
	default:
		cmd = exec.Command("xdg-open", location)
	}
	if err := cmd.Start(); err != nil {
		return path, fmt.Errorf("open browser: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return path, nil
}

func write(cache string) (string, error) {
	dir := filepath.Join(cache, "local-dev-runner")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("create guide directory: %w", err)
	}
	path := filepath.Join(dir, "guide.html")
	content, err := assets.ReadFile("guide.html")
	if err != nil {
		return "", err
	}
	temp, err := os.CreateTemp(dir, "guide-*.html")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(content); err != nil {
		_ = temp.Close()
		return "", err
	}
	if err = temp.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(temp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}
