package migrate

import "strings"

// Profile describes a supported Go migration target architecture.
// Laravel for Go (go.laravel.com, Go 1.27+) is the first-class default for
// applications, APIs, frontends, workers/workflows, and stateful CLIs.
type Profile struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	UsesLaravelGo   bool     `json:"uses_laravel_go"`
	Default         bool     `json:"default,omitzero"`
	MinGoVersion    string   `json:"min_go_version"`
	ModuleName      string   `json:"module_name"`
	RecommendedFor  []string `json:"recommended_for"`
	KeySubsystems   []string `json:"key_subsystems"`
	ScaffoldCommand string   `json:"scaffold_command"`
	Notes           string   `json:"notes"`
}

// TargetProfiles lists every supported destination architecture.
var TargetProfiles = []Profile{
	{
		ID:              "laravel-fullstack",
		Title:           "Laravel for Go Full-Stack Web App",
		UsesLaravelGo:   true,
		Default:         true,
		MinGoVersion:    "1.27",
		ModuleName:      "app",
		RecommendedFor:  []string{"web applications", "SaaS", "Next.js/Nuxt/Rails/Django/Laravel PHP monoliths", "frontend + backend migrations"},
		KeySubsystems:   []string{"routes/web.go", "routes/api.go", "Inertia v3 + React + TypeScript + Tailwind v4 + Vite Plus", "resources/views", "models + database/migrations", "auth + sessions + CSRF", "go.laravel.com/feature", "laraveltest + RefreshDatabase"},
		ScaffoldCommand: "laravel new <dir> --go",
		Notes:           "Default profile for full-stack apps. Supports Strangler Fig via github.com/erwin-rs/go-anything/laravel and compiles to a single Go binary plus public/build assets.",
	},
	{
		ID:              "laravel-api",
		Title:           "Laravel for Go API & Microservice",
		UsesLaravelGo:   true,
		MinGoVersion:    "1.27",
		ModuleName:      "app",
		RecommendedFor:  []string{"REST/JSON APIs", "Express/FastAPI/NestJS/Spring backends", "webhooks", "AI/RAG services"},
		KeySubsystems:   []string{"routes/api.go", "r.Validate[T]() + r.Query[T]()", "models + migrations", "rate-limiting + CORS", "go.laravel.com/ai", "OpenTelemetry tracing", "/up healthcheck"},
		ScaffoldCommand: "laravel new <dir> --go",
		Notes:           "Stateless API profile on Laravel for Go. Mounts standard net/http handlers with route.Handle and tests JSON contracts with laraveltest.GetJSON/PostJSON.",
	},
	{
		ID:              "laravel-worker",
		Title:           "Laravel for Go Worker, Cron & Durable Workflows",
		UsesLaravelGo:   true,
		MinGoVersion:    "1.27",
		ModuleName:      "app",
		RecommendedFor:  []string{"background workers", "Celery/BullMQ/Sidekiq queues", "cron routines", "ETL pipelines", "Telegram/Discord bots", "Temporal-style workflows"},
		KeySubsystems:   []string{"jobs/ + queue:work", "workflows/ (durable steps, sleep, wait/resume)", "commands/schedule.go", "tasks (ticks)", "http-client + processes", "queuetest + workflowtest"},
		ScaffoldCommand: "laravel new <dir> --go",
		Notes:           "Ideal for routines, daemons, scheduled jobs, and durable multi-step processes with graceful SIGTERM shutdown and built-in fakes.",
	},
	{
		ID:              "laravel-cli",
		Title:           "Laravel for Go Console Application",
		UsesLaravelGo:   true,
		MinGoVersion:    "1.27",
		ModuleName:      "app",
		RecommendedFor:  []string{"CLI tools with config/DB/services", "Click/Commander/Artisan/Cobra apps", "ops and automation routines"},
		KeySubsystems:   []string{"commands/ (console.Console)", "flag.FlagSet + Arguments()", "progress bars + prompts + tables", "Isolatable locks", "laraveltest.Command()"},
		ScaffoldCommand: "laravel new <dir> --go",
		Notes:           "Uses Laravel for Go console commands with structured stdout/stderr separation, signal handling, and isolated command testing.",
	},
	{
		ID:              "laravel-package",
		Title:           "Reusable Laravel for Go Package",
		UsesLaravelGo:   true,
		MinGoVersion:    "1.27",
		ModuleName:      "github.com/<org>/<pkg>",
		RecommendedFor:  []string{"shared internal modules", "Laravel Go extensions/plugins", "reusable middleware/drivers/integrations"},
		KeySubsystems:   []string{"laravel.Package (Register)", "laravel.Builder[T]", "app.Web/API/Bare/Commands/Migrations/Features", "laraveltest.New"},
		ScaffoldCommand: "go mod init github.com/<org>/<pkg> && go get go.laravel.com",
		Notes:           "Importable Go module that plugs into any Laravel for Go app via bootstrap/app.go Options.Packages.",
	},
	{
		ID:              "go-library",
		Title:           "Standalone Importable Go Library (Escape Hatch)",
		UsesLaravelGo:   false,
		MinGoVersion:    "1.27",
		ModuleName:      "github.com/<org>/<lib>",
		RecommendedFor:  []string{"pure algorithms/parsers/SDKs imported by third-party Go modules", "packages that cannot use module name app"},
		KeySubsystems:   []string{"Go 1.27 stdlib", "encoding/json/v2", "testing + fuzzing"},
		ScaffoldCommand: "go mod init github.com/<org>/<lib>",
		Notes:           "Explicit escape hatch when third-party Go modules must `go get` the migrated code directly (laravel new --go fixes the app module name to `app`).",
	},
	{
		ID:              "go-minimal",
		Title:           "Minimal Zero-Dependency Go Binary (Escape Hatch)",
		UsesLaravelGo:   false,
		MinGoVersion:    "1.27",
		ModuleName:      "github.com/<org>/<tool>",
		RecommendedFor:  []string{"tiny single-file UNIX filters", "WASM/embedded/CGO micro-utilities", "explicit opt-out of frameworks"},
		KeySubsystems:   []string{"Go 1.27 stdlib", "flag + os.Root + net/http"},
		ScaffoldCommand: "go mod init github.com/<org>/<tool>",
		Notes:           "Use only when the user explicitly opts out of Laravel for Go or targets constrained/WASM environments.",
	},
}

// LookupProfile finds a profile by ID (case-insensitive).
func LookupProfile(id string) (Profile, bool) {
	needle := strings.ToLower(strings.TrimSpace(id))
	for _, p := range TargetProfiles {
		if p.ID == needle {
			return p, true
		}
	}
	return Profile{}, false
}

// DependencyMapping maps a source-ecosystem library or framework concept onto
// Laravel for Go's built-in subsystems or Go ecosystem packages.
type DependencyMapping struct {
	SourceEcosystem string `json:"source_ecosystem"`
	SourceName      string `json:"source_name"`
	Category        string `json:"category"`
	LaravelTarget   string `json:"laravel_target"`
	Fit             string `json:"fit"` // builtin | exact | partial | none
	Notes           string `json:"notes"`
}

// RosettaStone maps common frameworks, ORMs, queues, auth, UI, and AI libraries
// across JavaScript/TypeScript, Python, PHP, Ruby, Java, and C# to Laravel for Go.
var RosettaStone = []DependencyMapping{
	// Web frameworks
	{SourceEcosystem: "JavaScript", SourceName: "express", Category: "http", LaravelTarget: "routes/web.go + routes/api.go + handlers/", Fit: "builtin", Notes: "Map Express routers to route.Group/Prefix and handlers; use route.Handle for raw net/http compatibility."},
	{SourceEcosystem: "JavaScript", SourceName: "fastify", Category: "http", LaravelTarget: "routes/api.go + r.Validate[T]()", Fit: "builtin", Notes: "Fastify JSON schemas map to typed validation structs with validation.For."},
	{SourceEcosystem: "JavaScript", SourceName: "@nestjs/core", Category: "http", LaravelTarget: "routes/ + handlers/ + services/services.go", Fit: "builtin", Notes: "Nest DI providers map to services.New + services.From(ctx); guards map to web.Middleware + auth.Ability."},
	{SourceEcosystem: "JavaScript", SourceName: "next", Category: "fullstack", LaravelTarget: "Inertia v3 + React + Vite Plus (INERTIA_SSR=true optional)", Fit: "builtin", Notes: "Port React pages to resources/js/pages/, Next API routes to routes/api.go, middleware.ts to Laravel middleware, SSR via npm run build:ssr."},
	{SourceEcosystem: "JavaScript", SourceName: "nuxt", Category: "fullstack", LaravelTarget: "Inertia v3 + Vue + Vite Plus", Fit: "builtin", Notes: "Inertia supports Vue page components natively alongside Laravel Go routes."},
	{SourceEcosystem: "JavaScript", SourceName: "hono", Category: "http", LaravelTarget: "routes/api.go + handlers/", Fit: "builtin", Notes: "Direct route & middleware mapping on net/http."},
	{SourceEcosystem: "Python", SourceName: "fastapi", Category: "http", LaravelTarget: "routes/api.go + r.Validate[T]() + r.Query[T]()", Fit: "builtin", Notes: "Pydantic request/query models map directly to typed Go validation structs."},
	{SourceEcosystem: "Python", SourceName: "django", Category: "fullstack", LaravelTarget: "Laravel for Go (models, migrations, auth, views/Inertia, commands)", Fit: "builtin", Notes: "Models -> models/, manage.py -> commands/, templates -> resources/views/ or Inertia, ORM -> go.laravel.com/model."},
	{SourceEcosystem: "Python", SourceName: "flask", Category: "http", LaravelTarget: "routes/ + handlers/ + resources/views/", Fit: "builtin", Notes: "Blueprints map to route.Prefix/Group and handler packages."},
	{SourceEcosystem: "PHP", SourceName: "laravel/framework", Category: "fullstack", LaravelTarget: "Laravel for Go (1:1 architecture)", Fit: "builtin", Notes: "Direct conceptual match: routes, controllers->handlers, Eloquent->models, Artisan->commands, Horizon->queues, Reverb->websockets, Pennant->feature."},
	{SourceEcosystem: "PHP", SourceName: "symfony/framework-bundle", Category: "fullstack", LaravelTarget: "Laravel for Go (routes, services, commands, migrations)", Fit: "builtin", Notes: "Services map to services/services.go, Console commands to commands/."},
	{SourceEcosystem: "Ruby", SourceName: "rails", Category: "fullstack", LaravelTarget: "Laravel for Go (resource routes, models, migrations, jobs, Inertia/views)", Fit: "builtin", Notes: "route.Resource maps 1:1 to Rails RESTful resources; ActiveJob -> jobs/, ActionCable -> broadcasting/websockets."},
	{SourceEcosystem: "Java", SourceName: "spring-boot", Category: "http", LaravelTarget: "Laravel for Go (routes, services, models, queues, tracing)", Fit: "builtin", Notes: "Spring controllers -> handlers/, @Scheduled -> commands/schedule.go, Actuator /health -> /up."},

	// Databases & ORMs
	{SourceEcosystem: "JavaScript", SourceName: "prisma", Category: "database", LaravelTarget: "database/migrations/ + models/ + go.laravel.com/model", Fit: "builtin", Notes: "Translate schema.prisma models & relations to forward-only Laravel Go migrations and model structs."},
	{SourceEcosystem: "JavaScript", SourceName: "drizzle-orm", Category: "database", LaravelTarget: "go.laravel.com/db + go.laravel.com/model", Fit: "builtin", Notes: "SQL-first queries map cleanly to db.Select/db.Table and model.Query[T]()."},
	{SourceEcosystem: "JavaScript", SourceName: "typeorm", Category: "database", LaravelTarget: "models/ + database/migrations/", Fit: "builtin", Notes: "Entities and migrations map to models/ and migrations.All."},
	{SourceEcosystem: "JavaScript", SourceName: "mongoose", Category: "database", LaravelTarget: "PostgreSQL JSONB / models or go.mongodb.org/mongo-driver/v2", Fit: "partial", Notes: "Ask in DECISIONS.md whether to consolidate onto PostgreSQL (Laravel default) or keep Mongo via services.From(ctx)."},
	{SourceEcosystem: "Python", SourceName: "sqlalchemy", Category: "database", LaravelTarget: "go.laravel.com/model + go.laravel.com/db + database/migrations/", Fit: "builtin", Notes: "Alembic migrations -> database/migrations/; sessions -> db.Transaction."},
	{SourceEcosystem: "Python", SourceName: "alembic", Category: "database", LaravelTarget: "database/migrations/ + laravel migrate", Fit: "builtin", Notes: "Forward-only migrations registered in migrations.All."},

	// Validation
	{SourceEcosystem: "JavaScript", SourceName: "zod", Category: "validation", LaravelTarget: "go.laravel.com/validation (r.Validate[T], validation.For, rule.Field)", Fit: "builtin", Notes: "Typed Go structs with Rules() method replace Zod schemas."},
	{SourceEcosystem: "Python", SourceName: "pydantic", Category: "validation", LaravelTarget: "go.laravel.com/validation + encoding/json/v2", Fit: "builtin", Notes: "Field rules, model.Unique/Exists, and custom rules built into Laravel Go."},

	// Queues, Jobs, Cron & Workflows
	{SourceEcosystem: "JavaScript", SourceName: "bullmq", Category: "queues", LaravelTarget: "jobs/ + go.laravel.com/queue + queue:work", Fit: "builtin", Notes: "Register jobs in jobs.All; supports database, Redis, SQS, and Laravel Cloud queues."},
	{SourceEcosystem: "Python", SourceName: "celery", Category: "queues", LaravelTarget: "jobs/ + commands/schedule.go + workflows/", Fit: "builtin", Notes: "Celery beat -> schedule.go; chains/chords -> go.laravel.com/workflow durable runs."},
	{SourceEcosystem: "Ruby", SourceName: "sidekiq", Category: "queues", LaravelTarget: "jobs/ + queue:work (Redis or database)", Fit: "builtin", Notes: "Direct job struct with Handle(ctx) error."},
	{SourceEcosystem: "JavaScript", SourceName: "node-cron", Category: "scheduling", LaravelTarget: "commands/schedule.go (schedule:run) or tasks (ticks)", Fit: "builtin", Notes: "Supports cron schedules, sub-minute tasks, and OnOneRunner locks."},
	{SourceEcosystem: "JavaScript", SourceName: "@temporalio/client", Category: "workflows", LaravelTarget: "go.laravel.com/workflow (durable multi-step Handle(*workflow.Run))", Fit: "builtin", Notes: "Steps, Sleep, WaitFor tokens, webhooks, retries, and workflowtest built in."},

	// Auth, Realtime, Storage, Mail, Cache, AI, Feature Flags
	{SourceEcosystem: "JavaScript", SourceName: "passport", Category: "auth", LaravelTarget: "go.laravel.com/auth + social-login", Fit: "builtin", Notes: "auth.Session[models.User], auth.Authenticate, policies, OAuth social login."},
	{SourceEcosystem: "JavaScript", SourceName: "next-auth", Category: "auth", LaravelTarget: "go.laravel.com/auth + go.laravel.com/auth/social", Fit: "builtin", Notes: "Session cookies + OAuth providers built into Laravel Go."},
	{SourceEcosystem: "JavaScript", SourceName: "socket.io", Category: "realtime", LaravelTarget: "go.laravel.com/broadcasting + websockets (Reverb) + Inertia LiveOn", Fit: "partial", Notes: "If clients require the exact Socket.IO wire protocol keep an adapter; otherwise migrate to Reverb WebSockets or SSE."},
	{SourceEcosystem: "JavaScript", SourceName: "ioredis", Category: "cache", LaravelTarget: "go.laravel.com/cache + go.laravel.com/redis", Fit: "builtin", Notes: "Built-in cache stores, locks, rate limiting, and Redis client."},
	{SourceEcosystem: "Python", SourceName: "redis", Category: "cache", LaravelTarget: "go.laravel.com/cache + go.laravel.com/redis", Fit: "builtin", Notes: "Built-in cache, session, queue, and Redis primitives."},
	{SourceEcosystem: "JavaScript", SourceName: "nodemailer", Category: "mail", LaravelTarget: "go.laravel.com/mail + mailtest", Fit: "builtin", Notes: "SMTP/SES/Resend/Postmark mailables with built-in test fake."},
	{SourceEcosystem: "JavaScript", SourceName: "@aws-sdk/client-s3", Category: "storage", LaravelTarget: "go.laravel.com/storage (S3-compatible disks & Laravel Cloud Object Storage)", Fit: "builtin", Notes: "Declarative disks in storage/ with local and S3 drivers."},
	{SourceEcosystem: "Python", SourceName: "boto3", Category: "storage", LaravelTarget: "go.laravel.com/storage (for S3) or aws-sdk-go-v2 (other AWS APIs)", Fit: "partial", Notes: "S3 maps directly to storage disks; other AWS services use aws-sdk-go-v2 in services/."},
	{SourceEcosystem: "JavaScript", SourceName: "ai", Category: "ai", LaravelTarget: "go.laravel.com/ai (Agents, Tools, Structured Output, .Vercel() stream, aitest)", Fit: "builtin", Notes: "Laravel Go AI SDK natively emits Vercel AI SDK useChat streams via stream.Vercel()!"},
	{SourceEcosystem: "JavaScript", SourceName: "openai", Category: "ai", LaravelTarget: "go.laravel.com/ai (OpenAI, Anthropic, Gemini, Ollama, xAI, failover)", Fit: "builtin", Notes: "Unified multi-provider AI SDK with conversation storage, embeddings, and aitest."},
	{SourceEcosystem: "Python", SourceName: "openai", Category: "ai", LaravelTarget: "go.laravel.com/ai", Fit: "builtin", Notes: "Unified multi-provider AI SDK with typed .Output[T]() and tool approvals."},
	{SourceEcosystem: "Python", SourceName: "langchain", Category: "ai", LaravelTarget: "go.laravel.com/ai + go.laravel.com/workflow", Fit: "builtin", Notes: "Agents, tools, sub-agents, structured output, embeddings, and durable approvals built in."},
	{SourceEcosystem: "JavaScript", SourceName: "launchdarkly-node-server-sdk", Category: "feature-flags", LaravelTarget: "go.laravel.com/feature (feature.Define, feature.Active, lottery.Odds)", Fit: "builtin", Notes: "Scoped & global feature flags with persistence and test fakes."},
	{SourceEcosystem: "JavaScript", SourceName: "react", Category: "frontend", LaravelTarget: "resources/js/pages/ via Inertia v3 + React + Vite Plus", Fit: "builtin", Notes: "Keep React components cleanly inside Laravel Go's built-in Inertia v3 + React + Tailwind v4 stack!"},
	{SourceEcosystem: "JavaScript", SourceName: "tailwindcss", Category: "frontend", LaravelTarget: "resources/css/app.css (Tailwind CSS v4 built into Laravel Go template)", Fit: "builtin", Notes: "Preconfigured with Vite Plus out of the box."},

	// CLI
	{SourceEcosystem: "JavaScript", SourceName: "commander", Category: "cli", LaravelTarget: "commands/ (go.laravel.com/console)", Fit: "builtin", Notes: "Subcommands, flags, arguments, styled output, progress bars, and laraveltest.Command."},
	{SourceEcosystem: "Python", SourceName: "click", Category: "cli", LaravelTarget: "commands/ (go.laravel.com/console)", Fit: "builtin", Notes: "Subcommands, prompts, exit codes, and testing."},
	{SourceEcosystem: "Python", SourceName: "typer", Category: "cli", LaravelTarget: "commands/ (go.laravel.com/console)", Fit: "builtin", Notes: "Subcommands, arguments, and options."},
}

// MatchDependency finds a Rosetta Stone mapping for a source package name.
func MatchDependency(ecosystem, name string) (DependencyMapping, bool) {
	needle := strings.ToLower(strings.TrimSpace(name))
	eco := strings.ToLower(strings.TrimSpace(ecosystem))
	for _, m := range RosettaStone {
		if strings.ToLower(m.SourceName) == needle && (eco == "" || strings.ToLower(m.SourceEcosystem) == eco) {
			return m, true
		}
	}
	for _, m := range RosettaStone {
		if strings.ToLower(m.SourceName) == needle {
			return m, true
		}
	}
	return DependencyMapping{}, false
}
