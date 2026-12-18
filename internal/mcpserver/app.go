package mcpserver

import (
	"context"

	"github.com/erwin-rs/go-anything/internal/migrate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type appArgs struct {
	Plan string `json:"plan,omitempty" jsonschema:"App plan path relative to the configured project root (defaults to migration-app.json)"`
}

type appCaptureArgs struct {
	appArgs
	Side string `json:"side" jsonschema:"baseline or candidate"`
}

func addAppTools(server *mcp.Server, path string, checkRoot func() error, readOnly, executes *mcp.ToolAnnotations, allowExec bool) {
	status := func(ctx context.Context, _ *mcp.CallToolRequest, args appArgs) (*mcp.CallToolResult, migrate.AppStatus, error) {
		if err := checkRoot(); err != nil {
			return nil, migrate.AppStatus{}, err
		}
		result, err := migrate.InspectApp(ctx, path, args.Plan)
		return nil, result, err
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: "app_status", Description: "Show whole-app verification state and the next unfinished unit.", Annotations: readOnly,
	}, status)

	if allowExec {
		mcp.AddTool(server, &mcp.Tool{
			Name: "app_capture", Description: "Run trusted commands for the selected side across the whole app and write evidence.", Annotations: executes,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args appCaptureArgs) (*mcp.CallToolResult, migrate.AppCapture, error) {
			if err := checkRoot(); err != nil {
				return nil, migrate.AppCapture{}, err
			}
			result, err := migrate.CaptureApp(ctx, path, args.Plan, args.Side)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name: "app_verify", Description: "Run both sides of a trusted app plan and check that every unit and integration match.", Annotations: executes,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args appArgs) (*mcp.CallToolResult, migrate.AppStatus, error) {
			if err := checkRoot(); err != nil {
				return nil, migrate.AppStatus{}, err
			}
			result, err := migrate.VerifyApp(ctx, path, args.Plan)
			return nil, result, err
		})
	}
}
