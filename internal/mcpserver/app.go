package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/erwin-rs/go-anything/internal/migrate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const planProperty = `"plan": {
	"type": "string",
	"description": "App plan path relative to the configured project root",
	"minLength": 1,
	"default": "migration-app.json"
}`

type appArgs struct {
	Plan string `json:"plan,omitempty"`
}

type appCaptureArgs struct {
	appArgs
	Side string `json:"side"`
}

func addAppTools(server *mcp.Server, path string, checkRoot func() error, readOnly, executes *mcp.ToolAnnotations, allowExec bool) {
	planSchema := json.RawMessage(`{
		"type":"object",
		"additionalProperties":false,
		"properties":{` + planProperty + `}
	}`)

	inspect := func(ctx context.Context, _ *mcp.CallToolRequest, args appArgs) (*mcp.CallToolResult, migrate.AppStatus, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.AppStatus{}, err
		}
		result, err := migrate.InspectApp(ctx, path, args.Plan)
		return nil, result, err
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "app_status",
		Description: "Show whole-app verification state and the next unfinished unit.",
		InputSchema: planSchema,
		Annotations: readOnly,
	}, inspect)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "app_gate",
		Description: "Check whole-app migration readiness across every unit and integration manifest. A validated mismatch returns ready=false.",
		InputSchema: planSchema,
		Annotations: readOnly,
	}, inspect)

	if allowExec {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "app_capture",
			Description: "Run trusted commands for the selected side across the whole app and write evidence.",
			InputSchema: json.RawMessage(`{
				"type":"object",
				"additionalProperties":false,
				"properties":{
					` + planProperty + `,
					"side":{"type":"string","enum":["baseline","candidate"]}
				},
				"required":["side"]
			}`),
			Annotations: executes,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args appCaptureArgs) (*mcp.CallToolResult, migrate.AppCapture, error) {
			if err := checkRoot(); err != nil {
				return nil, migrate.AppCapture{}, err
			}
			result, err := migrate.CaptureApp(ctx, path, args.Plan, args.Side)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "app_verify",
			Description: "Run both sides of a trusted app plan and check that every unit and integration match.",
			InputSchema: planSchema,
			Annotations: executes,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args appArgs) (*mcp.CallToolResult, migrate.AppStatus, error) {
			if err := checkRoot(); err != nil {
				return nil, migrate.AppStatus{}, err
			}
			result, err := migrate.VerifyApp(ctx, path, args.Plan)
			return nil, result, err
		})
	}
}
