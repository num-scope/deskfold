package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Discover only reads named manifests at the project root and at one
// level of common project folders. Suggestions are never executed here.
func Discover(root string) []Spec {
	var out []Spec
	for _, rel := range []string{".", "web", "api", "frontend", "backend", "client", "server", "app"} {
		path := filepath.Join(root, rel)
		exists := func(name string) bool {
			st, err := os.Lstat(filepath.Join(path, name))
			return err == nil && st.Mode().IsRegular()
		}
		add := func(label, command string) {
			out = append(out, Spec{Name: filepath.Base(path) + " · " + label, Command: command, Dir: path})
		}
		if exists("package.json") {
			var pkg struct {
				Scripts        map[string]string
				PackageManager string
			}
			info, _ := os.Stat(filepath.Join(path, "package.json"))
			if info != nil && info.Size() < 1<<20 {
				data, e := os.ReadFile(filepath.Join(path, "package.json"))
				if e == nil && json.Unmarshal(data, &pkg) == nil {
					manager, _, _ := strings.Cut(pkg.PackageManager, "@")
					if !slices.Contains([]string{"npm", "pnpm", "yarn", "bun"}, manager) {
						switch {
						case exists("pnpm-lock.yaml"):
							manager = "pnpm"
						case exists("yarn.lock"):
							manager = "yarn"
						case exists("bun.lockb") || exists("bun.lock"):
							manager = "bun"
						default:
							manager = "npm"
						}
					}
					for _, script := range []string{"dev", "start", "serve"} {
						if pkg.Scripts[script] != "" {
							add(script, manager+" run "+script)
							break
						}
					}
				}
			}
		}
		if exists("go.mod") && exists("main.go") {
			add("Go", "go run .")
		}
		if exists("pyproject.toml") || exists("requirements.txt") {
			python := "python3"
			if runtime.GOOS == "windows" {
				python = "python"
			}
			if exists("uv.lock") {
				python = "uv run python"
			}
			if exists("manage.py") {
				add("Django", python+" manage.py runserver")
			} else if exists("main.py") {
				add("Python", python+" main.py")
			}
		}
		if exists("compose.yaml") || exists("compose.yml") || exists("docker-compose.yml") || exists("docker-compose.yaml") {
			add("Compose", "docker compose up")
		}
		if exists("Cargo.toml") && exists("src/main.rs") {
			add("Rust", "cargo run")
		}
	}
	return out
}
