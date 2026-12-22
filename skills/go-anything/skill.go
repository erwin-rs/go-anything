package skill

import (
	"embed"
	"fmt"
	"path"
	"slices"
	"strings"
)

//go:embed SKILL.md
var Markdown string

//go:embed topics/*.md topics/lang/*.md
var topicsFS embed.FS

// Topics returns all available explain topic keys in sorted order.
func Topics() []string {
	var out []string
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := topicsFS.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			full := path.Join(dir, e.Name())
			if e.IsDir() {
				walk(full)
				continue
			}
			if strings.HasSuffix(e.Name(), ".md") {
				key := strings.TrimPrefix(full, "topics/")
				key = strings.TrimSuffix(key, ".md")
				out = append(out, key)
			}
		}
	}
	walk("topics")
	slices.Sort(out)
	return out
}

// Topic returns the embedded Markdown guide for topic (for example "laravel-go"
// or "lang/js-ts").
func Topic(name string) (string, error) {
	clean := strings.Trim(strings.TrimSpace(strings.ToLower(name)), "/")
	clean = strings.TrimSuffix(clean, ".md")
	if clean == "" || clean == "skill" || clean == "overview" {
		return Markdown, nil
	}
	data, err := topicsFS.ReadFile(path.Join("topics", clean+".md"))
	if err != nil {
		return "", fmt.Errorf("unknown topic %q (available: %s)", name, strings.Join(Topics(), ", "))
	}
	return string(data), nil
}
