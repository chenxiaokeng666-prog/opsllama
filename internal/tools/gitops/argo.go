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

package gitops

import (
	"context"
	"encoding/json"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/devops-thiago/opsllama/internal/tools"
	"github.com/devops-thiago/opsllama/internal/tools/k8s/crd"
)

var argoAppGVR = schema.GroupVersionResource{
	Group:    "argoproj.io",
	Version:  "v1alpha1",
	Resource: "applications",
}

// ArgoListAppsTool implements tools.Tool for argo_list_apps.
type ArgoListAppsTool struct{}

// Name returns the tool identifier.
func (ArgoListAppsTool) Name() string { return "argo_list_apps" }

// Description returns a short summary for the model.
func (ArgoListAppsTool) Description() string {
	return "List Argo CD applications and their sync/health status. Requires --enable-argocd."
}

// Schema returns the JSON Schema for the tool's arguments.
func (ArgoListAppsTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type":"object",
		"additionalProperties":false,
		"properties":{
			"namespace":{"type":"string","maxLength":63,"pattern":"^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$","description":"Argo CD namespace (empty = all namespaces)"},
			"cluster":{"type":"string","description":"Cluster name to target; omit for primary cluster","maxLength":253}
		},
		"required":[]
	}`)
}

// ArgoListAppsArgs holds the arguments for argo_list_apps.
type ArgoListAppsArgs struct {
	Namespace string `json:"namespace"`
	Cluster   string `json:"cluster,omitempty"`
}

// Validate parses and validates raw JSON arguments.
func (ArgoListAppsTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	var a ArgoListAppsArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, &tools.Envelope{Outcome: tools.OutcomeInvalidArgs, Summary: "invalid JSON", Error: err.Error()}
	}
	return a, nil
}

// Execute runs the tool and returns an envelope.
func (ArgoListAppsTool) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	a := args.(ArgoListAppsArgs)
	deps, clusterEnv := deps.ForCluster(a.Cluster)
	if clusterEnv != nil {
		return *clusterEnv, nil
	}

	type appSummary struct {
		Name          string `json:"name"`
		Namespace     string `json:"namespace"`
		Project       string `json:"project"`
		SyncStatus    string `json:"sync_status"`
		HealthStatus  string `json:"health_status"`
		DestServer    string `json:"dest_server"`
		DestNamespace string `json:"dest_namespace"`
	}

	return crd.ListAndSummarize(
		ctx, deps, argoAppGVR, a.Namespace,
		"Argo CD Application CRD not installed", "Argo CD application(s)",
		func(item unstructured.Unstructured) appSummary {
			spec, _ := crd.NestedMap(item.Object, "spec")
			status, _ := crd.NestedMap(item.Object, "status")
			sync, _ := crd.NestedMap(status, "sync")
			health, _ := crd.NestedMap(status, "health")
			dest, _ := crd.NestedMap(spec, "destination")

			return appSummary{
				Name:          item.GetName(),
				Namespace:     item.GetNamespace(),
				Project:       crd.StrField(spec, "project"),
				SyncStatus:    crd.StrField(sync, "status"),
				HealthStatus:  crd.StrField(health, "status"),
				DestServer:    crd.StrField(dest, "server"),
				DestNamespace: crd.StrField(dest, "namespace"),
			}
		},
	)
}

// ArgoGetAppTool implements tools.Tool for argo_get_app.
type ArgoGetAppTool struct{}

// Name returns the tool identifier.
func (ArgoGetAppTool) Name() string { return "argo_get_app" }

// Description returns a short summary for the model.
func (ArgoGetAppTool) Description() string {
	return "Get detailed sync status, resource health, and recent sync history for an Argo CD application. Requires --enable-argocd."
}

// Schema returns the JSON Schema for the tool's arguments.
func (ArgoGetAppTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type":"object",
		"additionalProperties":false,
		"properties":{
			"namespace":{"type":"string","minLength":1,"maxLength":63,"pattern":"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"},
			"name":{"type":"string","minLength":1,"maxLength":253},
			"cluster":{"type":"string","description":"Cluster name to target; omit for primary cluster","maxLength":253}
		},
		"required":["namespace","name"]
	}`)
}

// ArgoGetAppArgs holds the arguments for argo_get_app.
type ArgoGetAppArgs struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Cluster   string `json:"cluster,omitempty"`
}

// Validate parses and validates raw JSON arguments.
func (ArgoGetAppTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	var a ArgoGetAppArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, &tools.Envelope{Outcome: tools.OutcomeInvalidArgs, Summary: "invalid JSON", Error: err.Error()}
	}
	if a.Namespace == "" || a.Name == "" {
		return nil, &tools.Envelope{Outcome: tools.OutcomeInvalidArgs, Summary: "namespace and name are required"}
	}
	return a, nil
}

// Execute runs the tool and returns an envelope.
func (ArgoGetAppTool) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	a := args.(ArgoGetAppArgs)
	deps, clusterEnv := deps.ForCluster(a.Cluster)
	if clusterEnv != nil {
		return *clusterEnv, nil
	}

	obj, env, ctxErr := crd.GetDynamic(ctx, deps, argoAppGVR, a.Namespace, a.Name, "Argo CD Application CRD not installed")
	if ctxErr != nil {
		return tools.Envelope{}, ctxErr
	}
	if env != nil {
		return *env, nil
	}

	summarized := summarizeArgoApp(obj.Object)
	raw, marshalErr := json.Marshal(summarized)
	if marshalErr != nil {
		return tools.Envelope{Outcome: tools.OutcomeError, Summary: "failed to marshal app", Error: marshalErr.Error()}, nil
	}

	data, truncated := tools.TruncateForModel(json.RawMessage(raw), deps.Limits.MaxToolBytes)
	sum := fmt.Sprintf("Argo CD app %s/%s", a.Namespace, a.Name)
	if truncated {
		sum += tools.OutputTruncatedSuffix
	}
	return tools.Envelope{Outcome: tools.OutcomeOK, Summary: sum, Data: data, Truncated: truncated}, nil
}

const (
	maxArgoHistoryEntries   = 5
	maxArgoUnhealthyEntries = 25
)

// summarizeArgoApp strips bulky fields (managedFields, last-applied-configuration,
// full syncResult/status resource arrays) so multi-app inspections stay well within
// small context windows while preserving all sync, health, revision, and degraded
// resource details.
func summarizeArgoApp(obj map[string]any) map[string]any {
	out := make(map[string]any)
	for _, k := range []string{"apiVersion", "kind"} {
		if v, ok := obj[k]; ok {
			out[k] = v
		}
	}
	if meta, ok := obj["metadata"].(map[string]any); ok {
		out["metadata"] = summarizeArgoMetadata(meta)
	}
	if spec, ok := obj["spec"].(map[string]any); ok {
		out["spec"] = spec
	}
	if status, ok := obj["status"].(map[string]any); ok {
		out["status"] = summarizeArgoStatus(status)
	}
	return out
}

func summarizeArgoMetadata(meta map[string]any) map[string]any {
	out := make(map[string]any)
	for _, k := range []string{"name", "namespace", "labels", "creationTimestamp"} {
		if v, ok := meta[k]; ok {
			out[k] = v
		}
	}
	if anns, ok := meta["annotations"].(map[string]any); ok {
		filtered := make(map[string]any, len(anns))
		for k, v := range anns {
			if k == "kubectl.kubernetes.io/last-applied-configuration" {
				continue
			}
			filtered[k] = v
		}
		if len(filtered) > 0 {
			out["annotations"] = filtered
		}
	}
	return out
}

func summarizeArgoStatus(status map[string]any) map[string]any {
	out := make(map[string]any)
	for _, k := range []string{"sync", "health", "conditions", "reconciledAt", "summary"} {
		if v, ok := status[k]; ok {
			out[k] = v
		}
	}
	if op, ok := status["operationState"].(map[string]any); ok {
		out["operationState"] = summarizeOperationState(op)
	}
	if hist, ok := status["history"].([]any); ok && len(hist) > 0 {
		start := 0
		if len(hist) > maxArgoHistoryEntries {
			start = len(hist) - maxArgoHistoryEntries
		}
		out["history"] = hist[start:]
	}
	if resList, ok := status["resources"].([]any); ok {
		summary, nonHealthy := summarizeArgoResources(resList)
		out["resourcesSummary"] = summary
		if len(nonHealthy) > 0 {
			out["unhealthyOrOutOfSyncResources"] = nonHealthy
		}
	}
	return out
}

func summarizeOperationState(op map[string]any) map[string]any {
	out := make(map[string]any)
	for _, k := range []string{"phase", "message", "startedAt", "finishedAt", "retryCount"} {
		if v, ok := op[k]; ok {
			out[k] = v
		}
	}
	if sr, ok := op["syncResult"].(map[string]any); ok {
		compactSR := make(map[string]any)
		for _, k := range []string{"revision", "source", "sources"} {
			if v, ok := sr[k]; ok {
				compactSR[k] = v
			}
		}
		if res, ok := sr["resources"].([]any); ok {
			compactSR["resourceCount"] = len(res)
		}
		if len(compactSR) > 0 {
			out["syncResult"] = compactSR
		}
	}
	return out
}

func summarizeArgoResources(resList []any) (map[string]any, []any) {
	var synced, outOfSync, healthy, degradedOrOther int
	nonHealthy := make([]any, 0)
	for _, raw := range resList {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		syncStatus, _ := item["status"].(string)
		healthStatus := ""
		if h, ok := item["health"].(map[string]any); ok {
			healthStatus, _ = h["status"].(string)
		}
		if syncStatus == "Synced" {
			synced++
		} else {
			outOfSync++
		}
		switch healthStatus {
		case "Healthy":
			healthy++
		case "":
			// Resources without a health check (e.g. ConfigMaps/Jobs) are neutral unless out of sync.
		default:
			degradedOrOther++
		}
		if syncStatus != "Synced" || (healthStatus != "" && healthStatus != "Healthy") {
			if len(nonHealthy) < maxArgoUnhealthyEntries {
				nonHealthy = append(nonHealthy, item)
			}
		}
	}
	summary := map[string]any{
		"total":           len(resList),
		"synced":          synced,
		"outOfSync":       outOfSync,
		"healthy":         healthy,
		"degradedOrOther": degradedOrOther,
	}
	return summary, nonHealthy
}
