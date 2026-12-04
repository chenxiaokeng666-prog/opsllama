// Copyright 2026 Thiago Gonzaga
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package mcp wraps tools discovered from external MCP servers as opsllama
// tools.Tool instances with closed validation, secret scrubbing, truncation,
// and per-server circuit breakers.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	mcpclient "github.com/devops-thiago/opsllama/internal/clients/mcp"
	"github.com/devops-thiago/opsllama/internal/guard"
	"github.com/devops-thiago/opsllama/internal/tools"
)

const defaultCallTimeout = 30 * time.Second

// Caller invokes remote tools on connected MCP servers.
type Caller interface {
	CallTool(ctx context.Context, server, tool string, args map[string]any) (string, bool, error)
}

// RemoteTool adapts a single MCP server tool to opsllama's tools.Tool interface.
type RemoteTool struct {
	caller Caller
	desc   mcpclient.ToolDescriptor
}

// NewRemoteTool creates a RemoteTool for desc backed by caller.
func NewRemoteTool(caller Caller, desc mcpclient.ToolDescriptor) RemoteTool {
	return RemoteTool{caller: caller, desc: desc}
}

// Name returns the collision-safe local registry tool name (mcp_<server>_<tool>).
func (t RemoteTool) Name() string { return t.desc.RegisteredName }

// MaxOutputHint declares that MCP tool output is bounded by MaxToolBytes.
func (RemoteTool) MaxOutputHint() int { return tools.OutputHintCategoryTruncated }

// Description returns the server-supplied tool description prefixed with its server name.
func (t RemoteTool) Description() string {
	d := strings.TrimSpace(t.desc.Description)
	if d == "" {
		return fmt.Sprintf("MCP tool %s from server %s.", t.desc.RemoteName, t.desc.Server)
	}
	return fmt.Sprintf("[MCP:%s] %s", t.desc.Server, d)
}

// Schema returns the JSON Schema declared by the MCP server for this tool.
func (t RemoteTool) Schema() json.RawMessage {
	if len(t.desc.InputSchema) == 0 || !json.Valid(t.desc.InputSchema) {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return t.desc.InputSchema
}

// Validate checks that raw decodes into a JSON object map.
func (RemoteTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return map[string]any{}, nil
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		msg := fmt.Sprintf("invalid JSON object arguments: %v", err)
		return nil, &tools.Envelope{Outcome: tools.OutcomeInvalidArgs, Summary: msg, Error: msg}
	}
	if args == nil {
		args = map[string]any{}
	}
	return args, nil
}

// Execute invokes the remote MCP tool through the per-server circuit breaker,
// scrubs secrets, and truncates to deps.Limits.MaxToolBytes.
func (t RemoteTool) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	if t.caller == nil {
		return tools.Envelope{
			Outcome: tools.OutcomeError,
			Summary: "MCP client unavailable",
			Error:   "nil MCP caller",
		}, nil
	}
	margs, _ := args.(map[string]any)
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()

	type callResult struct {
		output  string
		isError bool
	}

	invoke := func() (any, error) {
		out, isErr, err := t.caller.CallTool(callCtx, t.desc.Server, t.desc.RemoteName, margs)
		if err != nil {
			return nil, err
		}
		return callResult{output: out, isError: isErr}, nil
	}

	var rawRes any
	var err error
	if cb := deps.Breakers.ForMCP(t.desc.Server); cb != nil {
		rawRes, err = guard.Execute(cb, invoke)
	} else {
		rawRes, err = invoke()
	}

	if err != nil {
		if ctx.Err() != nil {
			return tools.Envelope{}, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return tools.Envelope{
				Outcome:   tools.OutcomeError,
				Summary:   fmt.Sprintf("MCP tool %s/%s timed out", t.desc.Server, t.desc.RemoteName),
				Retryable: true,
			}, nil
		}
		if guard.IsOpenCircuit(err) {
			return tools.Envelope{Outcome: tools.OutcomeBreakerOpen, Summary: err.Error(), Retryable: false}, nil
		}
		scrubbedErr := tools.ScrubRedact(err.Error())
		return tools.Envelope{
			Outcome: tools.OutcomeError,
			Summary: fmt.Sprintf("MCP tool %s/%s failed: %s", t.desc.Server, t.desc.RemoteName, scrubbedErr),
			Error:   scrubbedErr,
		}, nil
	}

	res := rawRes.(callResult)
	scrubbedOut := tools.ScrubRedact(res.output)
	if res.isError {
		return tools.Envelope{
			Outcome: tools.OutcomeError,
			Summary: fmt.Sprintf("MCP tool %s/%s returned error: %s", t.desc.Server, t.desc.RemoteName, truncateSummary(scrubbedOut)),
			Error:   scrubbedOut,
		}, nil
	}

	payload := map[string]string{
		"server": t.desc.Server,
		"tool":   t.desc.RemoteName,
		"output": scrubbedOut,
	}
	data, truncated := tools.TruncateForModel(payload, deps.Limits.MaxToolBytes)
	sum := fmt.Sprintf("MCP tool %s/%s completed", t.desc.Server, t.desc.RemoteName)
	if truncated {
		sum += tools.OutputTruncatedSuffix
	}
	return tools.Envelope{
		Outcome:   tools.OutcomeOK,
		Summary:   sum,
		Data:      data,
		Truncated: truncated,
	}, nil
}

// RegisterTools registers non-mutating MCP tools (and mutating tools when
// enabled per server or globally) on reg and returns the count registered.
func RegisterTools(
	reg *tools.Registry,
	caller Caller,
	descriptors []mcpclient.ToolDescriptor,
	globalAllowMutating bool,
	logger *slog.Logger,
) int {
	count := 0
	for _, d := range descriptors {
		if d.Mutating && !d.AllowMutating && !globalAllowMutating {
			if logger != nil {
				logger.Info("skipping mutating MCP tool (pass --mcp-allow-mutating to enable)",
					"server", d.Server, "tool", d.RemoteName)
			}
			continue
		}
		reg.Register(NewRemoteTool(caller, d))
		count++
	}
	return count
}

func truncateSummary(s string) string {
	const limit = 160
	if len(s) <= limit {
		return s
	}
	return s[:limit-3] + "..."
}
