// Package mcpserver exposes migration tools for a single configured project.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/erwin-rs/go-anything/internal/migrate"
	"github.com/erwin-rs/go-anything/skills/go-anything"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const manifestProperty = `"manifest": {
	"type": "string",
	"description": "Manifest path relative to the configured project root",
	"minLength": 1,
	"default": "migration.json"
}`

type manifestArgs struct {
	Manifest string `json:"manifest"`
}

type diffArgs struct {
	manifestArgs
	Redact bool   `json:"redact,omitzero"`
	CaseID string `json:"case,omitempty"`
}

type captureArgs struct {
	manifestArgs
	Side string `json:"side"`
}

// NewServer builds an MCP server scoped to root and returns a cleanup function
// that closes the pinned project directory handle.
func NewServer(ctx context.Context, root, version string, allowExec bool) (*mcp.Server, func() error, error) {
	dir, err := openProject(root)
	if err != nil {
		return nil, nil, fmt.Errorf("project root: %w", err)
	}
	path := dir.Name()
	startup, err := dir.Stat(".")
	if err != nil {
		_ = dir.Close()
		return nil, nil, fmt.Errorf("project root: %w", err)
	}
	checkRoot := func() error {
		current, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("configured project root: %w", err)
		}
		if !os.SameFile(startup, current) {
			return errors.New("configured project root changed since startup. Restart the MCP server")
		}
		return nil
	}

	const skillURI = "go-anything://workflow/skill"
	const skillMIME = "text/markdown"
	server := mcp.NewServer(&mcp.Implementation{Name: "go-anything", Version: version}, &mcp.ServerOptions{
		Instructions: "Before porting code, read " + skillURI + " or run go-anything skill for the workflow and current documentation sources.",
	})
	server.AddResource(&mcp.Resource{
		URI:         skillURI,
		Name:        "migration-skill",
		Title:       "Go Anything migration workflow",
		Description: "Plan, port, and verify a migration to Go powered by Laravel for Go.",
		MIMEType:    skillMIME,
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI: skillURI, MIMEType: skillMIME, Text: skill.Markdown,
		}}}, nil
	})
	for _, topic := range skill.Topics() {
		topicName := topic
		topicURI := "go-anything://docs/" + topicName
		server.AddResource(&mcp.Resource{
			URI:         topicURI,
			Name:        "doc-" + topicName,
			Title:       "Go Anything guide: " + topicName,
			Description: "Progressive-disclosure migration guide for " + topicName,
			MIMEType:    skillMIME,
		}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			text, err := skill.Topic(topicName)
			if err != nil {
				return nil, err
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
				URI: topicURI, MIMEType: skillMIME, Text: text,
			}}}, nil
		})
	}
	// The SDK waits for in-flight requests when Run shuts down.
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(requestCtx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			requestCtx, cancel := context.WithCancel(requestCtx)
			defer cancel()
			stop := context.AfterFunc(ctx, cancel)
			defer stop()
			return next(requestCtx, method, req)
		}
	})
	readOnly := &mcp.ToolAnnotations{
		ReadOnlyHint:    true,
		DestructiveHint: new(false),
		IdempotentHint:  true,
		OpenWorldHint:   new(false),
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "inventory",
		Description: "List source languages and project markers in the configured project.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`),
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, migrate.InventoryResult, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.InventoryResult{}, err
		}
		result, err := migrate.Inventory(ctx, path)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "analyze",
		Description: "Inspect frameworks, routes, tables, commands, jobs, dependencies, Laravel for Go fit, and migration waves.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`),
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, migrate.AnalysisReport, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.AnalysisReport{}, err
		}
		result, err := migrate.Analyze(ctx, path)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "obligations_check",
		Description: "Read .go-anything/obligations.json and report open migration blockers, verified items, and human waivers.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`),
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, migrate.ObligationsReport, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.ObligationsReport{}, err
		}
		result, err := migrate.CheckObligations(ctx, path)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "next",
		Description: "Recommend the single next deterministic migration step or surface review_required blockers.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false,
			"properties":{` + planProperty + `}
		}`),
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args appArgs) (*mcp.CallToolResult, migrate.NextStep, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.NextStep{}, err
		}
		result, err := migrate.Next(ctx, path, args.Plan)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "rules",
		Description: "List recorded user-corrected behavioral rules in migration/RULES.md.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`),
		Annotations: readOnly,
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, migrate.RulesResult, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.RulesResult{}, err
		}
		result, err := migrate.ListRules(path)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "doctor",
		Description: "Check Go 1.27+, Laravel CLI, Node.js, database CLIs, headless browser, and offline Laravel Go docs readiness.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`),
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, migrate.DoctorReport, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.DoctorReport{}, err
		}
		return nil, migrate.Doctor(ctx, path), nil
	})

	manifestSchema := json.RawMessage(`{
		"type":"object",
		"additionalProperties":false,
		"properties":{` + manifestProperty + `}
	}`)
	compare := func(ctx context.Context, _ *mcp.CallToolRequest, args manifestArgs) (*mcp.CallToolResult, migrate.Comparison, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.Comparison{}, err
		}
		result, err := migrate.Compare(ctx, path, args.Manifest)
		return nil, result, err
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "compare",
		Description: "Validate both evidence files and report any differences.",
		InputSchema: manifestSchema,
		Annotations: readOnly,
	}, compare)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "gate",
		Description: "Check migration readiness. A validated mismatch returns ready=false.",
		InputSchema: manifestSchema,
		Annotations: readOnly,
	}, compare)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "diff",
		Description: "Inspect structured diffs, JSONPath mismatches, HTTP diffs, and root-cause groups for a unit.",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"additionalProperties":false,
			"properties":{
				` + manifestProperty + `,
				"redact":{"type":"boolean","description":"Redact raw values and show shapes/hashes only"},
				"case":{"type":"string","minLength":1,"description":"Filter to a single case ID"}
			}
		}`),
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args diffArgs) (*mcp.CallToolResult, migrate.Comparison, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.Comparison{}, err
		}
		result, err := migrate.CompareWithOptions(ctx, path, args.Manifest, migrate.CompareOptions{
			IncludeDiffs: true,
			Redact:       args.Redact,
			CaseID:       args.CaseID,
		})
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "contract",
		Description: "Compute and inspect the canonical SHA-256 baseline contract digest for a unit.",
		InputSchema: manifestSchema,
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args manifestArgs) (*mcp.CallToolResult, migrate.ContractReport, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.ContractReport{}, err
		}
		result, err := migrate.ComputeContract(ctx, path, args.Manifest)
		return nil, result, err
	})

	executes := &mcp.ToolAnnotations{
		ReadOnlyHint:    false,
		DestructiveHint: new(true),
		IdempotentHint:  false,
		OpenWorldHint:   new(true),
	}
	addAppTools(server, path, checkRoot, readOnly, executes, allowExec)

	if allowExec {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "capture",
			Description: "Execute the selected side of a trusted manifest and write or replace its evidence. The commands may modify files or contact external services.",
			InputSchema: json.RawMessage(`{
				"type":"object",
				"additionalProperties":false,
				"properties":{
					` + manifestProperty + `,
					"side":{"type":"string","enum":["baseline","candidate"]}
				},
				"required":["side"]
			}`),
			Annotations: executes,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args captureArgs) (*mcp.CallToolResult, migrate.CaptureResult, error) {
			if err := checkRoot(); err != nil {
				return nil, migrate.CaptureResult{}, err
			}
			result, err := migrate.Capture(ctx, path, args.Manifest, args.Side)
			return nil, result, err
		})
	}
	return server, dir.Close, nil
}

// Run serves migration tools on stdio until the client disconnects or ctx ends.
func Run(ctx context.Context, root, version string, allowExec bool) error {
	server, closeRoot, err := NewServer(ctx, root, version, allowExec)
	if err != nil {
		return err
	}
	defer closeRoot()
	return server.Run(ctx, &mcp.StdioTransport{})
}

func openProject(root string) (*os.Root, error) {
	path, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(path)
}
