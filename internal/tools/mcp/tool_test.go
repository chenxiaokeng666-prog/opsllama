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

package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	mcpclient "github.com/devops-thiago/opsllama/internal/clients/mcp"
	"github.com/devops-thiago/opsllama/internal/guard"
	"github.com/devops-thiago/opsllama/internal/tools"
	mcptools "github.com/devops-thiago/opsllama/internal/tools/mcp"
)

type fakeCaller struct {
	fn func(ctx context.Context, server, tool string, args map[string]any) (string, bool, error)
}

func (f fakeCaller) CallTool(ctx context.Context, server, tool string, args map[string]any) (string, bool, error) {
	return f.fn(ctx, server, tool, args)
}

func TestRemoteTool_ExecuteScrubsTruncatesAndBreaks(t *testing.T) {
	desc := mcpclient.ToolDescriptor{
		Server:         "grafana",
		RemoteName:     "query_logs",
		RegisteredName: "mcp_grafana_query_logs",
		Description:    "Query Grafana logs",
		InputSchema:    json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`),
	}

	tool := mcptools.NewRemoteTool(fakeCaller{
		fn: func(_ context.Context, server, name string, args map[string]any) (string, bool, error) {
			require.Equal(t, "grafana", server)
			require.Equal(t, "query_logs", name)
			require.Equal(t, "err", args["q"])
			return "token=ghp_1234567890abcdef1234567890abcdef1234 ok", false, nil
		},
	}, desc)

	require.Equal(t, "mcp_grafana_query_logs", tool.Name())
	require.Equal(t, tools.OutputHintCategoryTruncated, tool.MaxOutputHint())
	require.Contains(t, tool.Description(), "[MCP:grafana]")
	require.True(t, json.Valid(tool.Schema()))

	args, failEnv := tool.Validate([]byte(`{"q":"err"}`))
	require.Nil(t, failEnv)

	deps := tools.Deps{
		Breakers: guard.NewBreakers(),
		Limits:   tools.Limits{MaxToolBytes: 32 * 1024},
	}
	env, err := tool.Execute(context.Background(), args, deps)
	require.NoError(t, err)
	require.Equal(t, tools.OutcomeOK, env.Outcome)
	require.NotContains(t, string(env.Data), "ghp_1234567890")
	require.Contains(t, string(env.Data), "[REDACTED]")

	errTool := mcptools.NewRemoteTool(fakeCaller{
		fn: func(_ context.Context, _, _ string, _ map[string]any) (string, bool, error) {
			return "bad query", true, nil
		},
	}, desc)
	errEnv, err := errTool.Execute(context.Background(), map[string]any{}, tools.Deps{})
	require.NoError(t, err)
	require.Equal(t, tools.OutcomeError, errEnv.Outcome)
	require.Contains(t, errEnv.Summary, "returned error")

	failTool := mcptools.NewRemoteTool(fakeCaller{
		fn: func(_ context.Context, _, _ string, _ map[string]any) (string, bool, error) {
			return "", false, errors.New("connection refused")
		},
	}, desc)
	for i := 0; i < 3; i++ {
		e, execErr := failTool.Execute(context.Background(), map[string]any{}, deps)
		require.NoError(t, execErr)
		require.Equal(t, tools.OutcomeError, e.Outcome)
	}
	openEnv, err := failTool.Execute(context.Background(), map[string]any{}, deps)
	require.NoError(t, err)
	require.Equal(t, tools.OutcomeBreakerOpen, openEnv.Outcome)
}

func TestRegisterTools_FiltersMutating(t *testing.T) {
	descs := []mcpclient.ToolDescriptor{
		{Server: "s", RemoteName: "read_one", RegisteredName: "mcp_s_read_one"},
		{Server: "s", RemoteName: "drop_one", RegisteredName: "mcp_s_drop_one", Mutating: true},
		{Server: "s", RemoteName: "srv_ok", RegisteredName: "mcp_s_srv_ok", Mutating: true, AllowMutating: true},
	}

	reg := tools.NewRegistry()
	n := mcptools.RegisterTools(reg, fakeCaller{}, descs, false, nil)
	require.Equal(t, 2, n)
	_, ok := reg.Lookup("mcp_s_drop_one")
	require.False(t, ok)

	regAll := tools.NewRegistry()
	nAll := mcptools.RegisterTools(regAll, fakeCaller{}, descs, true, nil)
	require.Equal(t, 3, nAll)
}
