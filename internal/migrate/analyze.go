package migrate

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	maxAnalyzeScanFiles = 2000
	maxAnalyzeFileBytes = 256 << 10
)

// AnalysisReport is the rich, agent-first architectural blueprint produced by
// `go-anything analyze`.
type AnalysisReport struct {
	Schema             string              `json:"schema"`
	Inventory          InventoryResult     `json:"inventory"`
	Frameworks         []string            `json:"frameworks"`
	HasLaravelGo       bool                `json:"has_laravel_go"`
	RecommendedProfile Profile             `json:"recommended_profile"`
	Dependencies       []AnalyzedDep       `json:"dependencies"`
	Surface            DiscoveredSurface   `json:"surface"`
	Waves              []MigrationWave     `json:"waves"`
	Risks              []string            `json:"risks,omitempty"`
	OpenDecisions      []MigrationDecision `json:"open_decisions"`
}

// AnalyzedDep maps a discovered source dependency onto Laravel for Go.
type AnalyzedDep struct {
	Ecosystem     string `json:"ecosystem"`
	Name          string `json:"name"`
	Version       string `json:"version,omitempty"`
	Category      string `json:"category,omitempty"`
	LaravelTarget string `json:"laravel_target,omitempty"`
	Fit           string `json:"fit"` // builtin | exact | partial | unknown
	Notes         string `json:"notes,omitempty"`
}

// DiscoveredSurface captures externally observable contracts extracted by
// static inspection to seed the Obligation Registry.
type DiscoveredSurface struct {
	Routes   []SurfaceItem `json:"routes"`
	Commands []SurfaceItem `json:"commands"`
	Tables   []SurfaceItem `json:"tables"`
	Jobs     []SurfaceItem `json:"jobs"`
	Pages    []SurfaceItem `json:"pages"`
	EnvVars  []SurfaceItem `json:"env_vars"`
}

// SurfaceItem identifies one observable contract and where it was discovered.
type SurfaceItem struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // route | command | table | job | page | env_var
	Label  string `json:"label"`
	Source string `json:"source"`
}

// MigrationWave organizes units into dependency-ordered waves for parallel or
// sequential agent execution.
type MigrationWave struct {
	Wave        int      `json:"wave"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Units       []string `json:"units"`
}

// MigrationDecision seeds the grill-me design tree before coding starts.
type MigrationDecision struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Question    string   `json:"question"`
	Choices     []string `json:"choices"`
	Recommended string   `json:"recommended"`
}

var (
	reExpressRoute = regexp.MustCompile(`(?m)\b(?:app|router)\.(get|post|put|patch|delete|options|head|all)\(\s*['"` + "`" + `]([^'"` + "`" + `]+)['"` + "`" + `]`)
	reFastAPIRoute = regexp.MustCompile(`(?m)@(?:app|router|bp)\.(get|post|put|patch|delete|route)\(\s*['"]([^'"]+)['"]`)
	reDjangoPath   = regexp.MustCompile(`(?m)\b(?:path|re_path)\(\s*['"]([^'"]+)['"]`)
	reLaravelRoute = regexp.MustCompile(`(?m)Route::(get|post|put|patch|delete|any)\(\s*['"]([^'"]+)['"]`)
	reLaravelGoRt  = regexp.MustCompile(`(?m)\broute\.(Get|Post|Put|Patch|Delete|Handle|Inertia|View)\(\s*"([^"]+)"`)
	reGoHandleFunc = regexp.MustCompile(`(?m)\.HandleFunc\(\s*"([^"]+)"`)
	reRailsRoute   = regexp.MustCompile(`(?m)^\s*(get|post|put|patch|delete|resources?)\s+['":]([^'",\s]+)`)

	reSQLCreateTable = regexp.MustCompile(`(?im)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?["` + "`" + `]?([a-zA-Z_][a-zA-Z0-9_]*)["` + "`" + `]?`)
	rePrismaModel    = regexp.MustCompile(`(?m)^model\s+([A-Z][a-zA-Z0-9_]*)\s*\{`)
	reSchemaCreate   = regexp.MustCompile(`(?m)Schema::create\(\s*['"]([a-zA-Z0-9_]+)['"]`)

	reCLICommand = regexp.MustCompile(`(?m)(?:\.command\(\s*['"]([^'"]+)['"]|@(?:app|cli)\.command\(\s*(?:['"]([^'"]+)['"])?|Use:\s*"([a-zA-Z0-9:_-]+)")`)
	reJobDef     = regexp.MustCompile(`(?m)(?:@(?:celery|app)\.task|new\s+Queue\(\s*['"]([^'"]+)['"]|cron\.schedule\(\s*['"]([^'"]+)['"]|implements\s+ShouldQueue|class\s+([A-Z]\w*Job)\b)`)
	reEnvRef     = regexp.MustCompile(`(?:process\.env\.([A-Z][A-Z0-9_]{2,})|os\.Getenv\(\s*"([A-Z][A-Z0-9_]{2,})"|os\.environ(?:\.get)?\(\s*['"]([A-Z][A-Z0-9_]{2,})['"]|env\.(?:String|Int|Bool)\(\s*"([A-Z][A-Z0-9_]{2,})")`)
)

// Analyze inspects a repository in depth, detecting frameworks, dependencies,
// routes, tables, commands, jobs, pages, env vars, Laravel for Go fit, and an
// ordered migration wave plan.
func Analyze(ctx context.Context, root string) (AnalysisReport, error) {
	inv, err := Inventory(ctx, root)
	if err != nil {
		return AnalysisReport{}, err
	}
	project, err := openProject(root)
	if err != nil {
		return AnalysisReport{}, fmt.Errorf("project root: %w", err)
	}
	defer project.Close()

	report := AnalysisReport{
		Schema:       "go-anything/analyze@1",
		Inventory:    inv,
		Frameworks:   []string{},
		Dependencies: []AnalyzedDep{},
		Surface: DiscoveredSurface{
			Routes:   []SurfaceItem{},
			Commands: []SurfaceItem{},
			Tables:   []SurfaceItem{},
			Jobs:     []SurfaceItem{},
			Pages:    []SurfaceItem{},
			EnvVars:  []SurfaceItem{},
		},
	}

	frameworkSet := make(map[string]bool)
	depSet := make(map[string]AnalyzedDep)
	routeSet := make(map[string]SurfaceItem)
	cmdSet := make(map[string]SurfaceItem)
	tableSet := make(map[string]SurfaceItem)
	jobSet := make(map[string]SurfaceItem)
	pageSet := make(map[string]SurfaceItem)
	envSet := make(map[string]SurfaceItem)

	addFramework := func(name string) {
		if name != "" {
			frameworkSet[name] = true
		}
	}
	addDep := func(eco, name, version string) {
		key := eco + ":" + strings.ToLower(name)
		if _, exists := depSet[key]; exists {
			return
		}
		dep := AnalyzedDep{Ecosystem: eco, Name: name, Version: version, Fit: "unknown"}
		if m, ok := MatchDependency(eco, name); ok {
			dep.Category = m.Category
			dep.LaravelTarget = m.LaravelTarget
			dep.Fit = m.Fit
			dep.Notes = m.Notes
		}
		depSet[key] = dep
	}

	// 1. Parse dependency manifests from discovered markers.
	for _, marker := range inv.Markers {
		base := strings.ToLower(filepath.Base(marker.Path))
		data, readErr := readRegular(project, marker.Path, maxAnalyzeFileBytes)
		if readErr != nil {
			continue
		}
		switch base {
		case "package.json":
			parsePackageJSON(data, addFramework, addDep)
		case "requirements.txt":
			parseRequirementsTxt(data, addFramework, addDep)
		case "pyproject.toml":
			parsePyprojectToml(data, addFramework, addDep)
		case "composer.json":
			parseComposerJSON(data, addFramework, addDep)
		case "gemfile":
			parseGemfile(data, addFramework, addDep)
		case "go.mod":
			text := string(data)
			if strings.Contains(text, "go.laravel.com") {
				report.HasLaravelGo = true
				addFramework("Laravel for Go")
			}
		case ".env.example":
			scanner := bufio.NewScanner(strings.NewReader(string(data)))
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				if k, _, ok := strings.Cut(line, "="); ok {
					k = strings.TrimSpace(k)
					if k != "" {
						id := "env:" + sanitizeID(k)
						envSet[id] = SurfaceItem{ID: id, Kind: "env_var", Label: k, Source: marker.Path}
					}
				}
			}
		case "openapi.json", "swagger.json":
			parseOpenAPIJSON(data, marker.Path, routeSet)
		}
	}

	// 2. Bounded static source scan for routes, tables, commands, jobs, pages, env vars.
	scanned := 0
	rootAbs := project.Name()
	_ = filepath.WalkDir(rootAbs, func(abs string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil {
			return nil
		}
		rel, err := filepath.Rel(rootAbs, abs)
		if err != nil || rel == "." {
			return nil
		}
		slash := filepath.ToSlash(rel)
		name := strings.ToLower(d.Name())
		if d.IsDir() {
			if ignoredDirs[name] || name == "migration" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		if scanned >= maxAnalyzeScanFiles {
			return filepath.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(name))

		// Detect Next.js / Inertia / template pages by path convention.
		if isPageFile(slash, ext) {
			id := "page:" + sanitizeID(slash)
			pageSet[id] = SurfaceItem{ID: id, Kind: "page", Label: slash, Source: slash}
		}
		if isNextAPIRoute(slash) {
			routePath := deriveNextRoutePath(slash)
			id := "route:any-" + sanitizeID(routePath)
			routeSet[id] = SurfaceItem{ID: id, Kind: "route", Label: "ANY " + routePath, Source: slash}
		}

		if !isScannableSourceExt(ext) {
			return nil
		}
		scanned++
		data, err := readRegular(project, rel, maxAnalyzeFileBytes)
		if err != nil {
			return nil
		}
		text := string(data)
		scanSourceSurface(slash, text, routeSet, cmdSet, tableSet, jobSet, envSet)
		return nil
	})

	// Sort and populate report slices deterministically.
	for fw := range frameworkSet {
		report.Frameworks = append(report.Frameworks, fw)
	}
	slices.Sort(report.Frameworks)

	for _, dep := range depSet {
		report.Dependencies = append(report.Dependencies, dep)
	}
	slices.SortFunc(report.Dependencies, func(a, b AnalyzedDep) int {
		if a.Fit != b.Fit {
			return fitRank(a.Fit) - fitRank(b.Fit)
		}
		return cmp.Compare(a.Name, b.Name)
	})

	report.Surface.Routes = sortedSurface(routeSet)
	report.Surface.Commands = sortedSurface(cmdSet)
	report.Surface.Tables = sortedSurface(tableSet)
	report.Surface.Jobs = sortedSurface(jobSet)
	report.Surface.Pages = sortedSurface(pageSet)
	report.Surface.EnvVars = sortedSurface(envSet)

	// Choose recommended profile (Laravel for Go first!).
	report.RecommendedProfile = recommendProfile(report)
	report.Waves = buildMigrationWaves(report)
	report.Risks = identifyMigrationRisks(report)
	report.OpenDecisions = buildOpenDecisions(report)

	return report, nil
}

func parsePackageJSON(data []byte, addFramework func(string), addDep func(string, string, string)) {
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return
	}
	all := make(map[string]string, len(pkg.Dependencies)+len(pkg.DevDependencies))
	for k, v := range pkg.DevDependencies {
		all[k] = v
	}
	for k, v := range pkg.Dependencies {
		all[k] = v
	}
	fwMap := map[string]string{
		"next": "Next.js", "nuxt": "Nuxt", "express": "Express", "fastify": "Fastify",
		"@nestjs/core": "NestJS", "hono": "Hono", "react": "React", "vue": "Vue",
		"svelte": "Svelte", "tailwindcss": "Tailwind CSS", "@inertiajs/react": "Inertia React",
	}
	for name, ver := range all {
		if fw, ok := fwMap[name]; ok {
			addFramework(fw)
		}
		if _, isMain := pkg.Dependencies[name]; isMain {
			addDep("JavaScript", name, ver)
		}
	}
}

func parseRequirementsTxt(data []byte, addFramework func(string), addDep func(string, string, string)) {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}
		name := strings.FieldsFunc(line, func(r rune) bool {
			return r == '=' || r == '>' || r == '<' || r == '~' || r == '[' || r == ' ' || r == ';'
		})[0]
		addPythonPkg(name, addFramework, addDep)
	}
}

func parsePyprojectToml(data []byte, addFramework func(string), addDep func(string, string, string)) {
	text := strings.ToLower(string(data))
	for _, pkg := range []string{"fastapi", "django", "flask", "celery", "sqlalchemy", "alembic", "pydantic", "redis", "click", "typer", "openai", "langchain", "boto3"} {
		if strings.Contains(text, `"`+pkg) || strings.Contains(text, `'`+pkg) || strings.Contains(text, pkg+` =`) {
			addPythonPkg(pkg, addFramework, addDep)
		}
	}
}

func addPythonPkg(name string, addFramework func(string), addDep func(string, string, string)) {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return
	}
	switch low {
	case "fastapi":
		addFramework("FastAPI")
	case "django":
		addFramework("Django")
	case "flask":
		addFramework("Flask")
	case "celery":
		addFramework("Celery")
	}
	addDep("Python", low, "")
}

func parseComposerJSON(data []byte, addFramework func(string), addDep func(string, string, string)) {
	var comp struct {
		Require map[string]string `json:"require"`
	}
	if json.Unmarshal(data, &comp) != nil {
		return
	}
	for name, ver := range comp.Require {
		if name == "php" || strings.HasPrefix(name, "ext-") {
			continue
		}
		if name == "laravel/framework" {
			addFramework("Laravel PHP")
		}
		if strings.HasPrefix(name, "symfony/") {
			addFramework("Symfony")
		}
		addDep("PHP", name, ver)
	}
}

func parseGemfile(data []byte, addFramework func(string), addDep func(string, string, string)) {
	re := regexp.MustCompile(`gem\s+['"]([^'"]+)['"]`)
	for _, m := range re.FindAllStringSubmatch(string(data), -1) {
		name := m[1]
		if name == "rails" {
			addFramework("Ruby on Rails")
		}
		if name == "sidekiq" {
			addFramework("Sidekiq")
		}
		addDep("Ruby", name, "")
	}
}

func parseOpenAPIJSON(data []byte, src string, routeSet map[string]SurfaceItem) {
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return
	}
	for path, methods := range doc.Paths {
		for method := range methods {
			m := strings.ToUpper(method)
			switch m {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
				id := "route:" + sanitizeID(m+"-"+path)
				routeSet[id] = SurfaceItem{ID: id, Kind: "route", Label: m + " " + path, Source: src}
			}
		}
	}
}

func scanSourceSurface(src, text string, routes, cmds, tables, jobs, envs map[string]SurfaceItem) {
	addRoute := func(method, path string) {
		m := strings.ToUpper(strings.TrimSpace(method))
		p := strings.TrimSpace(path)
		if p == "" {
			return
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		id := "route:" + sanitizeID(m+"-"+p)
		if _, exists := routes[id]; !exists {
			routes[id] = SurfaceItem{ID: id, Kind: "route", Label: m + " " + p, Source: src}
		}
	}
	for _, m := range reExpressRoute.FindAllStringSubmatch(text, -1) {
		addRoute(m[1], m[2])
	}
	for _, m := range reFastAPIRoute.FindAllStringSubmatch(text, -1) {
		method := m[1]
		if method == "route" {
			method = "ANY"
		}
		addRoute(method, m[2])
	}
	for _, m := range reDjangoPath.FindAllStringSubmatch(text, -1) {
		addRoute("ANY", m[1])
	}
	for _, m := range reLaravelRoute.FindAllStringSubmatch(text, -1) {
		addRoute(m[1], m[2])
	}
	for _, m := range reLaravelGoRt.FindAllStringSubmatch(text, -1) {
		method := strings.ToUpper(m[1])
		if method == "HANDLE" || method == "INERTIA" || method == "VIEW" {
			method = "GET"
		}
		addRoute(method, m[2])
	}
	for _, m := range reGoHandleFunc.FindAllStringSubmatch(text, -1) {
		if meth, p, ok := strings.Cut(m[1], " "); ok {
			addRoute(meth, p)
		} else {
			addRoute("ANY", m[1])
		}
	}
	for _, m := range reRailsRoute.FindAllStringSubmatch(text, -1) {
		addRoute(m[1], m[2])
	}

	for _, m := range reSQLCreateTable.FindAllStringSubmatch(text, -1) {
		tbl := strings.ToLower(m[1])
		id := "table:" + sanitizeID(tbl)
		tables[id] = SurfaceItem{ID: id, Kind: "table", Label: tbl, Source: src}
	}
	for _, m := range rePrismaModel.FindAllStringSubmatch(text, -1) {
		tbl := strings.ToLower(m[1])
		id := "table:" + sanitizeID(tbl)
		tables[id] = SurfaceItem{ID: id, Kind: "table", Label: m[1], Source: src}
	}
	for _, m := range reSchemaCreate.FindAllStringSubmatch(text, -1) {
		tbl := strings.ToLower(m[1])
		id := "table:" + sanitizeID(tbl)
		tables[id] = SurfaceItem{ID: id, Kind: "table", Label: tbl, Source: src}
	}

	for _, m := range reCLICommand.FindAllStringSubmatch(text, -1) {
		label := cmp.Or(m[1], m[2], m[3])
		if label != "" {
			id := "command:" + sanitizeID(label)
			cmds[id] = SurfaceItem{ID: id, Kind: "command", Label: label, Source: src}
		}
	}
	for _, m := range reJobDef.FindAllStringSubmatch(text, -1) {
		label := cmp.Or(m[1], m[2], m[3], filepath.Base(src))
		id := "job:" + sanitizeID(label)
		jobs[id] = SurfaceItem{ID: id, Kind: "job", Label: label, Source: src}
	}
	for _, m := range reEnvRef.FindAllStringSubmatch(text, -1) {
		v := cmp.Or(m[1], m[2], m[3], m[4])
		if v != "" {
			id := "env:" + sanitizeID(v)
			envs[id] = SurfaceItem{ID: id, Kind: "env_var", Label: v, Source: src}
		}
	}
}

func isPageFile(slash, ext string) bool {
	if strings.Contains(slash, "pages/") || strings.Contains(slash, "views/") || strings.Contains(slash, "templates/") {
		switch ext {
		case ".tsx", ".jsx", ".vue", ".svelte", ".html", ".ejs", ".erb", ".hbs", ".jinja", ".jinja2", ".php":
			return true
		}
	}
	return false
}

func isNextAPIRoute(slash string) bool {
	return (strings.Contains(slash, "app/") && (strings.HasSuffix(slash, "/route.ts") || strings.HasSuffix(slash, "/route.js"))) ||
		(strings.Contains(slash, "pages/api/") && (strings.HasSuffix(slash, ".ts") || strings.HasSuffix(slash, ".js")))
}

func deriveNextRoutePath(slash string) string {
	if _, after, ok := strings.Cut(slash, "app/"); ok {
		dir := filepath.ToSlash(filepath.Dir(after))
		if dir == "." {
			return "/"
		}
		return "/" + dir
	}
	if _, after, ok := strings.Cut(slash, "pages/"); ok {
		noExt := strings.TrimSuffix(strings.TrimSuffix(after, ".ts"), ".js")
		noExt = strings.TrimSuffix(noExt, "/index")
		return "/" + noExt
	}
	return "/" + slash
}

func isScannableSourceExt(ext string) bool {
	switch ext {
	case ".go", ".js", ".mjs", ".cjs", ".jsx", ".ts", ".mts", ".tsx",
		".py", ".rb", ".php", ".java", ".kt", ".cs", ".rs", ".sql", ".prisma", ".sh":
		return true
	default:
		return false
	}
}

func sortedSurface(m map[string]SurfaceItem) []SurfaceItem {
	out := make([]SurfaceItem, 0, len(m))
	for _, item := range m {
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b SurfaceItem) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

func fitRank(fit string) int {
	switch fit {
	case "none":
		return 0
	case "unknown":
		return 1
	case "partial":
		return 2
	case "exact":
		return 3
	case "builtin":
		return 4
	default:
		return 5
	}
}

func recommendProfile(r AnalysisReport) Profile {
	hasFrontend := len(r.Surface.Pages) > 0 ||
		slices.Contains(r.Frameworks, "Next.js") ||
		slices.Contains(r.Frameworks, "Nuxt") ||
		slices.Contains(r.Frameworks, "React") ||
		slices.Contains(r.Frameworks, "Vue") ||
		slices.Contains(r.Frameworks, "Laravel PHP") ||
		slices.Contains(r.Frameworks, "Django") ||
		slices.Contains(r.Frameworks, "Ruby on Rails")
	hasHTTP := len(r.Surface.Routes) > 0 ||
		slices.Contains(r.Frameworks, "Express") ||
		slices.Contains(r.Frameworks, "Fastify") ||
		slices.Contains(r.Frameworks, "FastAPI") ||
		slices.Contains(r.Frameworks, "Flask") ||
		slices.Contains(r.Frameworks, "NestJS") ||
		slices.Contains(r.Frameworks, "Hono")
	hasJobs := len(r.Surface.Jobs) > 0 || slices.Contains(r.Frameworks, "Celery") || slices.Contains(r.Frameworks, "Sidekiq")
	hasCLI := len(r.Surface.Commands) > 0

	var id string
	switch {
	case hasFrontend:
		id = "laravel-fullstack"
	case hasHTTP:
		id = "laravel-api"
	case hasJobs:
		id = "laravel-worker"
	case hasCLI:
		id = "laravel-cli"
	default:
		id = "laravel-fullstack"
	}
	p, _ := LookupProfile(id)
	return p
}

func buildMigrationWaves(r AnalysisReport) []MigrationWave {
	var waves []MigrationWave
	waveNum := 1
	if len(r.Surface.Tables) > 0 {
		waves = append(waves, MigrationWave{
			Wave:        waveNum,
			Name:        "schema-and-models",
			Description: "Port database schema to Laravel for Go database/migrations/, models/, and database/factories/.",
			Units:       []string{"db-schema", "models"},
		})
		waveNum++
	}
	waves = append(waves, MigrationWave{
		Wave:        waveNum,
		Name:        "front-door-and-core",
		Description: "Scaffold Laravel for Go app, wire github.com/erwin-rs/go-anything/laravel Strangler Fig proxy, and port core domain actions.",
		Units:       []string{"front-door", "core-domain"},
	})
	waveNum++
	if len(r.Surface.Routes) > 0 {
		waves = append(waves, MigrationWave{
			Wave:        waveNum,
			Name:        "http-and-api",
			Description: "Port routes & handlers into routes/api.go and routes/web.go with r.Validate[T]() and probe-http v2 parity.",
			Units:       []string{"http-api"},
		})
		waveNum++
	}
	if len(r.Surface.Jobs) > 0 || len(r.Surface.Commands) > 0 {
		waves = append(waves, MigrationWave{
			Wave:        waveNum,
			Name:        "jobs-workflows-and-cli",
			Description: "Port background jobs, cron routines, durable workflows, and console commands into jobs/, workflows/, and commands/.",
			Units:       []string{"workers-cli"},
		})
		waveNum++
	}
	if len(r.Surface.Pages) > 0 {
		waves = append(waves, MigrationWave{
			Wave:        waveNum,
			Name:        "frontend-inertia-or-views",
			Description: "Port UI pages to Inertia v3 + React + Tailwind v4 (resources/js/pages/) or resources/views/ and verify with probe-browser.",
			Units:       []string{"web-ui"},
		})
		waveNum++
	}
	waves = append(waves, MigrationWave{
		Wave:        waveNum,
		Name:        "integration-and-lift",
		Description: "Verify end-to-end integration, reach 0% fallback rate & 0 obligation blockers, run go-anything app lift, and emit permanent laraveltest feature tests.",
		Units:       []string{"integration"},
	})
	return waves
}

func identifyMigrationRisks(r AnalysisReport) []string {
	var risks []string
	unknownCount := 0
	for _, dep := range r.Dependencies {
		if dep.Fit == "partial" || dep.Fit == "none" {
			risks = append(risks, fmt.Sprintf("dependency %q (%s) has %s fit in Laravel Go: %s", dep.Name, dep.Ecosystem, dep.Fit, dep.Notes))
		} else if dep.Fit == "unknown" {
			unknownCount++
		}
	}
	if unknownCount > 0 {
		risks = append(risks, fmt.Sprintf("%d source dependencies are not in the built-in Rosetta Stone; research Go/Laravel Go replacements before coding", unknownCount))
	}
	if len(r.Surface.Routes) > 0 {
		risks = append(risks, "Laravel for Go's kernel strips trailing slashes and applies CSRF/session middleware on routes/web.go; verify exact route parity with probe-http v2")
	}
	if r.Inventory.Truncated {
		risks = append(risks, "inventory scan was truncated due to repository size; verify additional packages/surfaces explicitly")
	}
	return risks
}

func buildOpenDecisions(r AnalysisReport) []MigrationDecision {
	return []MigrationDecision{
		{
			ID:          "Q1",
			Title:       "Target Go Architecture Profile",
			Question:    "Which target profile should host the migrated Go codebase?",
			Choices:     []string{"laravel-fullstack", "laravel-api", "laravel-worker", "laravel-cli", "laravel-package", "go-library", "go-minimal"},
			Recommended: r.RecommendedProfile.ID,
		},
		{
			ID:          "Q2",
			Title:       "Database Engine",
			Question:    "Which database driver should the Laravel for Go app target?",
			Choices:     []string{"postgres (Laravel Go default)", "sqlite", "mysql/mariadb", "none"},
			Recommended: "postgres (Laravel Go default)",
		},
		{
			ID:          "Q3",
			Title:       "Frontend Migration Strategy",
			Question:    "If the project includes UI/HTML, should it migrate to Inertia v3 + React + Tailwind v4 + Vite Plus, server-rendered resources/views/ (html/template), or stay API-only?",
			Choices:     []string{"Inertia v3 + React + Vite Plus (SSR optional)", "resources/views/ (html/template)", "API-only"},
			Recommended: "Inertia v3 + React + Vite Plus (SSR optional)",
		},
		{
			ID:          "Q4",
			Title:       "Parity Equivalence Bar",
			Question:    "What equivalence bar should go-anything enforce?",
			Choices:     []string{"Byte-exact (v1 default)", "Semantic JSON + explicit dynamic masks (uuid, timestamp, csrf, laravel_cookie)"},
			Recommended: "Semantic JSON + explicit dynamic masks (uuid, timestamp, csrf, laravel_cookie)",
		},
		{
			ID:          "Q5",
			Title:       "Cutover Mode",
			Question:    "Should migration roll out incrementally via github.com/erwin-rs/go-anything/laravel Strangler Fig proxy + feature flags, or cut over in one standalone release?",
			Choices:     []string{"Incremental Strangler Fig (Front Door + feature flags + shadow)", "Standalone cutover after full app gate"},
			Recommended: "Incremental Strangler Fig (Front Door + feature flags + shadow)",
		},
	}
}
