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

package agent_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/opsllama/opsllama/internal/agent"
	"github.com/opsllama/opsllama/internal/testfakes"
	"github.com/opsllama/opsllama/internal/tools"
)

func TestLoop_RejectsEvidenceForUnexecutedTool_ThenAcceptsGroundedRetry(t *testing.T) {
	reg := tools.NewRegistry()
	reg.Register(newEchoTool("k8s_get_pod"))
	reg.Register(agent.FinalReportTool{})

	turns := []testfakes.OllamaTurn{
		{ToolCalls: []testfakes.OllamaToolCall{
			{Name: "k8s_get_pod", Arguments: map[string]any{"name": "api-0"}},
		}},
		// First final_report cites helm_get_release which was never called.
		{ToolCalls: []testfakes.OllamaToolCall{{Name: "final_report", Arguments: map[string]any{
			"status":      "findings_only",
			"summary":     "api-0 probe failing due to version mismatch",
			"evidence":    []any{map[string]any{"tool": "helm_get_release", "finding": "chart version mismatch"}},
			"next_action": "check chart",
			"confidence":  "medium",
		}}}},
		// Retry cites only the executed tool and moves unconfirmed cause to hypotheses.
		{ToolCalls: []testfakes.OllamaToolCall{{Name: "final_report", Arguments: map[string]any{
			"status":   "findings_only",
			"summary":  "api-0 liveness probe returned no such file or directory",
			"evidence": []any{map[string]any{"tool": "k8s_get_pod", "finding": "liveness probe failed: no such file or directory"}},
			"hypotheses": []any{map[string]any{
				"claim":      "Chart version differs from cluster version",
				"confirm_by": "Run helm_get_release on the namespace",
			}},
			"next_action": "Inspect helm release version",
			"confidence":  "medium",
		}}}},
	}

	report, err := runLoop(t, turns, reg, buildDeps(), minBudget())
	require.NoError(t, err)
	require.Equal(t, agent.StatusFindingsOnly, report.Status)
	require.Len(t, report.Evidence, 1)
	require.Equal(t, "k8s_get_pod", report.Evidence[0].Tool)
	require.Len(t, report.Hypotheses, 1)
}

func TestLoop_RefusesRepeatedlyUngroundedReport(t *testing.T) {
	reg := tools.NewRegistry()
	reg.Register(agent.FinalReportTool{})

	ungrounded := testfakes.OllamaTurn{ToolCalls: []testfakes.OllamaToolCall{{
		Name: "final_report",
		Arguments: map[string]any{
			"status":      "findings_only",
			"summary":     "Service has 0 endpoints",
			"evidence":    []any{map[string]any{"tool": "k8s_check_endpoints", "finding": "0 ready endpoints"}},
			"next_action": "check deployment",
			"confidence":  "high",
		},
	}}}

	report, err := runLoop(t, []testfakes.OllamaTurn{ungrounded, ungrounded}, reg, buildDeps(), minBudget())
	require.NoError(t, err)
	require.Equal(t, agent.StatusInconclusive, report.Status)
	require.Contains(t, report.Summary, "was not executed")
}

func TestLoop_RejectsFindingsOnlyWhenCitedToolErrored(t *testing.T) {
	reg := tools.NewRegistry()
	reg.Register(stubTool{
		name: "k8s_get_pod",
		execute: func(_ context.Context, _ any, _ tools.Deps) (tools.Envelope, error) {
			return tools.Envelope{Outcome: tools.OutcomeError, Summary: "RBAC forbidden", Error: "forbidden"}, nil
		},
	})
	reg.Register(agent.FinalReportTool{})

	turns := []testfakes.OllamaTurn{
		{ToolCalls: []testfakes.OllamaToolCall{
			{Name: "k8s_get_pod", Arguments: map[string]any{}},
		}},
		// Citing an errored tool with findings_only should be rejected.
		{ToolCalls: []testfakes.OllamaToolCall{{Name: "final_report", Arguments: map[string]any{
			"status":      "findings_only",
			"summary":     "pod crashed",
			"evidence":    []any{map[string]any{"tool": "k8s_get_pod", "finding": "pod could not be read"}},
			"next_action": "grant RBAC",
			"confidence":  "low",
		}}}},
		// Retry uses blocked status honestly.
		{ToolCalls: []testfakes.OllamaToolCall{{Name: "final_report", Arguments: map[string]any{
			"status":      "blocked",
			"summary":     "Pod check failed with RBAC error",
			"evidence":    []any{map[string]any{"tool": "k8s_get_pod", "finding": "RBAC forbidden"}},
			"next_action": "grant RBAC read permissions",
			"confidence":  "high",
		}}}},
	}

	report, err := runLoop(t, turns, reg, buildDeps(), minBudget())
	require.NoError(t, err)
	require.Equal(t, agent.StatusBlocked, report.Status)
}

func TestLoop_RejectsSpeculativeEvidence_MovesToHypotheses(t *testing.T) {
	reg := tools.NewRegistry()
	reg.Register(newEchoTool("k8s_check_endpoints"))
	reg.Register(agent.FinalReportTool{})

	turns := []testfakes.OllamaTurn{
		{ToolCalls: []testfakes.OllamaToolCall{
			{Name: "k8s_check_endpoints", Arguments: map[string]any{"namespace": "prod"}},
		}},
		// Speculative cause inside evidence must be rejected.
		{ToolCalls: []testfakes.OllamaToolCall{{Name: "final_report", Arguments: map[string]any{
			"status":      "findings_only",
			"summary":     "metrics-svc has no endpoints",
			"evidence":    []any{map[string]any{"tool": "k8s_check_endpoints", "finding": "metrics-svc has 0 endpoints, likely a broken selector"}},
			"next_action": "check deployment",
			"confidence":  "medium",
		}}}},
		// Retried report states the observation in evidence and hypothesis separately.
		{ToolCalls: []testfakes.OllamaToolCall{{Name: "final_report", Arguments: map[string]any{
			"status":   "findings_only",
			"summary":  "metrics-svc has 0 ready endpoints; backing component check needed",
			"evidence": []any{map[string]any{"tool": "k8s_check_endpoints", "finding": "service metrics-svc has 0 ready endpoints"}},
			"hypotheses": []any{map[string]any{
				"claim":      "Optional chart component is disabled or selector mismatches pods",
				"confirm_by": "Inspect owning Deployment/StatefulSet and Helm chart values",
			}},
			"next_action": "Verify whether metrics component is enabled",
			"confidence":  "medium",
		}}}},
	}

	report, err := runLoop(t, turns, reg, buildDeps(), minBudget())
	require.NoError(t, err)
	require.Equal(t, agent.StatusFindingsOnly, report.Status)
	require.Len(t, report.Hypotheses, 1)
}

func TestLoop_AcceptsWhitespacePaddedExecutedToolName(t *testing.T) {
	reg := tools.NewRegistry()
	reg.Register(newEchoTool("k8s_get_pod"))
	reg.Register(agent.FinalReportTool{})

	turns := []testfakes.OllamaTurn{
		{ToolCalls: []testfakes.OllamaToolCall{
			{Name: "k8s_get_pod", Arguments: map[string]any{"name": "api-0"}},
		}},
		{ToolCalls: []testfakes.OllamaToolCall{{Name: "final_report", Arguments: map[string]any{
			"status":      "findings_only",
			"summary":     "api-0 crashed",
			"evidence":    []any{map[string]any{"tool": " k8s_get_pod ", "finding": "exit code 137"}},
			"next_action": "check memory limit",
			"confidence":  "high",
		}}}},
	}

	report, err := runLoop(t, turns, reg, buildDeps(), minBudget())
	require.NoError(t, err)
	require.Equal(t, agent.StatusFindingsOnly, report.Status)
	require.Equal(t, "k8s_get_pod", report.Evidence[0].Tool)
}
