package migrate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	maxInventoryEntries = 20_000
	maxInventoryDepth   = 32
	maxInventoryMarkers = 256
)

type InventoryResult struct {
	Files     int             `json:"files"`
	Languages []LanguageCount `json:"languages"`
	Markers   []ProjectMarker `json:"markers"`
	Truncated bool            `json:"truncated"`
}

type LanguageCount struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
}

type ProjectMarker struct {
	Path     string `json:"path"`
	Language string `json:"language"`
}

var sourceLanguages = map[string]string{
	".go": "Go", ".py": "Python", ".pyw": "Python", ".pyi": "Python",
	".js": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript", ".jsx": "JavaScript",
	".ts": "TypeScript", ".mts": "TypeScript", ".cts": "TypeScript", ".tsx": "TypeScript",
	".rb": "Ruby", ".rake": "Ruby", ".rs": "Rust", ".java": "Java",
	".kt": "Kotlin", ".kts": "Kotlin", ".scala": "Scala", ".swift": "Swift",
	".cs": "C#", ".fs": "F#", ".fsx": "F#", ".vb": "Visual Basic",
	".c": "C", ".h": "C/C++", ".cpp": "C++", ".cc": "C++", ".cxx": "C++",
	".hpp": "C++", ".hh": "C++", ".m": "Objective-C", ".mm": "Objective-C++",
	".php": "PHP", ".pl": "Perl", ".pm": "Perl", ".lua": "Lua",
	".sh": "Shell", ".bash": "Shell", ".zsh": "Shell", ".fish": "Shell",
	".ps1": "PowerShell", ".psm1": "PowerShell", ".bat": "Batch", ".cmd": "Batch",
	".ex": "Elixir", ".exs": "Elixir", ".erl": "Erlang", ".hrl": "Erlang",
	".hs": "Haskell", ".ml": "OCaml", ".mli": "OCaml", ".clj": "Clojure", ".cljs": "Clojure",
	".dart": "Dart", ".r": "R", ".jl": "Julia", ".zig": "Zig", ".nim": "Nim", ".sql": "SQL",
}

var projectMarkers = map[string]string{
	"go.mod": "Go", "go.work": "Go",
	"pyproject.toml": "Python", "requirements.txt": "Python", "pipfile": "Python",
	"setup.py": "Python", "setup.cfg": "Python", "uv.lock": "Python", "alembic.ini": "Python", "manage.py": "Python",
	"package.json": "JavaScript", "deno.json": "JavaScript", "deno.jsonc": "JavaScript",
	"bun.lock": "JavaScript", "bun.lockb": "JavaScript", "bunfig.toml": "JavaScript", "pnpm-lock.yaml": "JavaScript",
	"tsconfig.json": "TypeScript", "jsconfig.json": "JavaScript",
	"vite.config.ts": "Frontend", "vite.config.js": "Frontend", "next.config.ts": "Frontend", "next.config.mjs": "Frontend", "next.config.js": "Frontend", "nuxt.config.ts": "Frontend",
	"schema.prisma": "Database", "drizzle.config.ts": "Database", "drizzle.config.js": "Database",
	"gemfile": "Ruby", "rakefile": "Ruby", "cargo.toml": "Rust",
	"pom.xml": "Java", "build.gradle": "JVM", "build.gradle.kts": "JVM",
	"build.sbt": "Scala", "package.swift": "Swift", "cmakelists.txt": "C/C++",
	"makefile": "Build", "justfile": "Build", "taskfile.yml": "Build",
	"dockerfile": "Container", "docker-compose.yml": "Container", "docker-compose.yaml": "Container", "compose.yml": "Container", "compose.yaml": "Container",
	"composer.json": "PHP", "artisan": "PHP",
	"mix.exs": "Elixir", "rebar.config": "Erlang", "stack.yaml": "Haskell",
	"dune-project": "OCaml", "deps.edn": "Clojure", "pubspec.yaml": "Dart",
	"project.toml": "Julia", "build.zig": "Zig", "renv.lock": "R",
	".env.example": "Config", "openapi.yaml": "API", "openapi.yml": "API", "openapi.json": "API", "swagger.json": "API",
}

var ignoredDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".bzr": true,
	".go-anything": true, ".anything-go": true, ".demo-build": true, ".superpowers": true,
	"node_modules": true, "bower_components": true, "vendor": true, "pods": true,
	"build": true, "dist": true, "target": true, "out": true, "_build": true,
	"cmakefiles": true, "obj": true, "coverage": true, "buck-out": true,
	".next": true, ".nuxt": true, ".astro": true, ".svelte-kit": true, ".output": true,
	".venv": true, "venv": true, "__pycache__": true, ".tox": true, ".nox": true,
	".gradle": true, ".cache": true, ".pytest_cache": true, ".mypy_cache": true,
	".ruff_cache": true, ".turbo": true, ".idea": true, ".vscode": true,
}

// Inventory scans a bounded project tree for source files and ecosystem markers.
func Inventory(ctx context.Context, root string) (InventoryResult, error) {
	if err := ctx.Err(); err != nil {
		return InventoryResult{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return InventoryResult{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	scan := inventoryScan{
		remaining: maxInventoryEntries,
		counts:    make(map[string]int),
		result: InventoryResult{
			Languages: []LanguageCount{},
			Markers:   []ProjectMarker{},
		},
	}
	if err := scan.walk(ctx, project, ".", 0); err != nil {
		return InventoryResult{}, err
	}
	for language, files := range scan.counts {
		scan.result.Languages = append(scan.result.Languages, LanguageCount{Language: language, Files: files})
	}
	slices.SortFunc(scan.result.Languages, func(a, b LanguageCount) int {
		return cmp.Compare(a.Language, b.Language)
	})
	slices.SortFunc(scan.result.Markers, func(a, b ProjectMarker) int {
		return cmp.Compare(a.Path, b.Path)
	})
	return scan.result, nil
}

type inventoryScan struct {
	remaining int
	counts    map[string]int
	result    InventoryResult
}

func (s *inventoryScan) walk(ctx context.Context, root *os.Root, path string, depth int) error {
	dir, err := root.Open(path)
	if err != nil {
		return fmt.Errorf("inventory %q: %w", path, err)
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(min(128, s.remaining+1))
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("inventory %q: %w", path, readErr)
		}
		for _, entry := range entries {
			if s.remaining == 0 {
				s.result.Truncated = true
				return nil
			}
			s.remaining--
			if entry.Type()&fs.ModeSymlink != 0 {
				continue
			}
			name := strings.ToLower(entry.Name())
			child := filepath.Join(path, entry.Name())
			switch {
			case entry.IsDir():
				if ignoredDirs[name] {
					continue
				}
				if depth == maxInventoryDepth {
					s.result.Truncated = true
					continue
				}
				if err := s.walk(ctx, root, child, depth+1); err != nil {
					return err
				}
			case entry.Type().IsRegular():
				s.recordFile(child, name)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
}

func (s *inventoryScan) recordFile(path, name string) {
	s.result.Files++
	ext := filepath.Ext(name)
	language := sourceLanguages[ext]
	if language != "" {
		s.counts[language]++
	}
	marker := projectMarkers[name]
	if marker == "" {
		switch ext {
		case ".csproj":
			marker = "C#"
		case ".fsproj":
			marker = "F#"
		case ".vbproj":
			marker = "Visual Basic"
		case ".sln":
			marker = ".NET"
		case ".gemspec":
			marker = "Ruby"
		}
	}
	if marker == "" {
		return
	}
	if len(s.result.Markers) == maxInventoryMarkers {
		s.result.Truncated = true
		return
	}
	s.result.Markers = append(s.result.Markers, ProjectMarker{Path: filepath.ToSlash(path), Language: marker})
}
