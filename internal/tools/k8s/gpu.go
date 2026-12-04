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

package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/devops-thiago/opsllama/internal/tools"
)

// GPUOverviewArgs holds arguments for k8s_gpu_overview.
type GPUOverviewArgs struct {
	Namespace string `json:"namespace"`
	Cluster   string `json:"cluster,omitempty"`
}

// GPUOverviewTool implements tools.Tool for k8s_gpu_overview.
type GPUOverviewTool struct{}

// Name returns the tool identifier.
func (GPUOverviewTool) Name() string { return "k8s_gpu_overview" }

// MaxOutputHint returns the OutputHintCategoryTruncated marker.
func (GPUOverviewTool) MaxOutputHint() int { return tools.OutputHintCategoryTruncated }

// Description returns a short summary for the model.
func (GPUOverviewTool) Description() string {
	return "Inspect cluster GPU nodes (capacity, allocatable, requested, available, GPU/NFD labels, taints), pending or unhealthy GPU pods, and GPU device-plugin/operator DaemonSets."
}

// Schema returns the JSON Schema for the tool's arguments.
func (GPUOverviewTool) Schema() json.RawMessage {
	return json.RawMessage(schemaOptionalNamespaceOnly)
}

// Validate parses and validates raw JSON arguments.
func (GPUOverviewTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	a, env := unmarshalArgs[GPUOverviewArgs](raw)
	if env != nil {
		return nil, env
	}
	if env := validateOptionalNamespaceLabel(a.Namespace); env != nil {
		return nil, env
	}
	if env := validateOptionalClusterName(a.Cluster); env != nil {
		return nil, env
	}
	return a, nil
}

type gpuNodeSummary struct {
	Name        string            `json:"name"`
	Ready       bool              `json:"ready"`
	Capacity    map[string]int64  `json:"capacity,omitempty"`
	Allocatable map[string]int64  `json:"allocatable,omitempty"`
	Requested   map[string]int64  `json:"requested,omitempty"`
	Available   map[string]int64  `json:"available,omitempty"`
	GPULabels   map[string]string `json:"gpu_labels,omitempty"`
	Taints      []nodeTaint       `json:"taints,omitempty"`
}

type pendingGPUPod struct {
	Namespace        string            `json:"namespace"`
	Name             string            `json:"name"`
	Requested        map[string]int64  `json:"requested"`
	RuntimeClassName string            `json:"runtime_class_name,omitempty"`
	NodeSelector     map[string]string `json:"node_selector,omitempty"`
	Tolerations      []podToleration   `json:"tolerations,omitempty"`
	UnschedulableMsg string            `json:"unschedulable_reason,omitempty"`
}

type unhealthyGPUPod struct {
	Namespace string           `json:"namespace"`
	Name      string           `json:"name"`
	NodeName  string           `json:"node_name,omitempty"`
	Phase     string           `json:"phase"`
	Requested map[string]int64 `json:"requested"`
	Reason    string           `json:"reason,omitempty"`
	ExitCode  *int32           `json:"exit_code,omitempty"`
}

type gpuDaemonSetSummary struct {
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Desired     int32  `json:"desired"`
	Ready       int32  `json:"ready"`
	Unavailable int32  `json:"unavailable"`
}

type gpuOverviewResult struct {
	GPUNodes            []gpuNodeSummary      `json:"gpu_nodes,omitempty"`
	PendingGPUPods      []pendingGPUPod       `json:"pending_gpu_pods,omitempty"`
	UnhealthyGPUPods    []unhealthyGPUPod     `json:"unhealthy_gpu_pods,omitempty"`
	RunningGPUPodsCount int                   `json:"running_gpu_pods_count"`
	GPUDaemonSets       []gpuDaemonSetSummary `json:"gpu_daemonsets,omitempty"`
}

// Execute runs the tool and returns an envelope.
func (GPUOverviewTool) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	a := args.(GPUOverviewArgs)
	deps, env := deps.ForCluster(a.Cluster)
	if env != nil {
		return *env, nil
	}

	res, err := collectGPUOverview(ctx, deps, a.Namespace)
	if err != nil {
		return tools.TryMapKubeError(err)
	}

	sum := fmt.Sprintf(
		"%d GPU node(s), %d running GPU pod(s), %d pending GPU pod(s), %d unhealthy GPU pod(s), %d GPU DaemonSet(s)",
		len(res.GPUNodes), res.RunningGPUPodsCount, len(res.PendingGPUPods), len(res.UnhealthyGPUPods), len(res.GPUDaemonSets),
	)
	if len(res.GPUNodes) == 0 && len(res.PendingGPUPods) == 0 && len(res.UnhealthyGPUPods) == 0 && len(res.GPUDaemonSets) == 0 {
		sum = "no GPU nodes, GPU pods, or GPU DaemonSets detected in cluster"
	}

	data, truncated := tools.TruncateForModel(res, deps.Limits.MaxToolBytes)
	if truncated {
		sum += truncatedSuffix
	}
	return tools.Envelope{
		Outcome:   tools.OutcomeOK,
		Summary:   sum,
		Data:      data,
		Truncated: truncated,
	}, nil
}

func collectGPUOverview(ctx context.Context, deps tools.Deps, nsFilter string) (gpuOverviewResult, error) {
	var nodes []corev1.Node
	if err := paginateList(
		func(opts metav1.ListOptions) (*corev1.NodeList, error) {
			return deps.Kube.CoreV1().Nodes().List(ctx, opts)
		},
		func(page *corev1.NodeList) string { return page.Continue },
		func(page *corev1.NodeList) bool {
			nodes = append(nodes, page.Items...)
			return true
		},
	); err != nil {
		return gpuOverviewResult{}, err
	}

	// List pods cluster-wide so per-node GPU allocation totals are accurate even when filtering pod findings by namespace.
	var pods []corev1.Pod
	if err := paginateList(
		func(opts metav1.ListOptions) (*corev1.PodList, error) {
			return deps.Kube.CoreV1().Pods("").List(ctx, opts)
		},
		func(page *corev1.PodList) string { return page.Continue },
		func(page *corev1.PodList) bool {
			pods = append(pods, page.Items...)
			return true
		},
	); err != nil {
		return gpuOverviewResult{}, err
	}

	var daemonSets []appsv1.DaemonSet
	if err := paginateList(
		func(opts metav1.ListOptions) (*appsv1.DaemonSetList, error) {
			return deps.Kube.AppsV1().DaemonSets("").List(ctx, opts)
		},
		func(page *appsv1.DaemonSetList) string { return page.Continue },
		func(page *appsv1.DaemonSetList) bool {
			daemonSets = append(daemonSets, page.Items...)
			return true
		},
	); err != nil {
		return gpuOverviewResult{}, err
	}

	nodeReq, pendingPods, unhealthyPods, runningCount := aggregatePodGPUs(pods, nsFilter)
	return gpuOverviewResult{
		GPUNodes:            buildGPUNodeSummaries(nodes, nodeReq),
		PendingGPUPods:      pendingPods,
		UnhealthyGPUPods:    unhealthyPods,
		RunningGPUPodsCount: runningCount,
		GPUDaemonSets:       filterGPUDaemonSets(daemonSets),
	}, nil
}

func aggregatePodGPUs(pods []corev1.Pod, nsFilter string) (map[string]map[string]int64, []pendingGPUPod, []unhealthyGPUPod, int) {
	nodeReq := make(map[string]map[string]int64)
	var pending []pendingGPUPod
	var unhealthy []unhealthyGPUPod
	running := 0

	for i := range pods {
		p := &pods[i]
		reqs := podGPURequests(p)
		if len(reqs) == 0 {
			continue
		}
		if p.Spec.NodeName != "" && p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
			if nodeReq[p.Spec.NodeName] == nil {
				nodeReq[p.Spec.NodeName] = make(map[string]int64)
			}
			for k, v := range reqs {
				nodeReq[p.Spec.NodeName][k] += v
			}
		}

		if nsFilter != "" && p.Namespace != nsFilter {
			continue
		}
		if p.Status.Phase == corev1.PodPending {
			pending = append(pending, buildPendingGPUPod(p, reqs))
			continue
		}
		if reason, exitCode, bad := podUnhealthyDetail(p); bad {
			unhealthy = append(unhealthy, unhealthyGPUPod{
				Namespace: p.Namespace,
				Name:      p.Name,
				NodeName:  p.Spec.NodeName,
				Phase:     string(p.Status.Phase),
				Requested: reqs,
				Reason:    tools.ScrubRedact(reason),
				ExitCode:  exitCode,
			})
			continue
		}
		if p.Status.Phase == corev1.PodRunning {
			running++
		}
	}
	return nodeReq, pending, unhealthy, running
}

func buildPendingGPUPod(p *corev1.Pod, reqs map[string]int64) pendingGPUPod {
	entry := pendingGPUPod{
		Namespace:        p.Namespace,
		Name:             p.Name,
		Requested:        reqs,
		NodeSelector:     scrubbedStringMap(p.Spec.NodeSelector),
		Tolerations:      summarizeTolerations(p.Spec.Tolerations),
		UnschedulableMsg: tools.ScrubRedact(podScheduledMessage(p)),
	}
	if p.Spec.RuntimeClassName != nil {
		entry.RuntimeClassName = *p.Spec.RuntimeClassName
	}
	return entry
}

func buildGPUNodeSummaries(nodes []corev1.Node, nodeReq map[string]map[string]int64) []gpuNodeSummary {
	var out []gpuNodeSummary
	for i := range nodes {
		n := &nodes[i]
		capMap := extractGPUResources(n.Status.Capacity)
		allocMap := extractGPUResources(n.Status.Allocatable)
		labels := filterGPULabels(n.Labels)
		reqMap := nodeReq[n.Name]
		if len(capMap) == 0 && len(allocMap) == 0 && len(labels) == 0 && len(reqMap) == 0 {
			continue
		}

		availMap := make(map[string]int64, len(allocMap))
		for k, alloc := range allocMap {
			avail := max(alloc-reqMap[k], 0)
			availMap[k] = avail
		}
		_, ready := nodeConditions(n)
		out = append(out, gpuNodeSummary{
			Name:        n.Name,
			Ready:       ready,
			Capacity:    nonEmptyIntMap(capMap),
			Allocatable: nonEmptyIntMap(allocMap),
			Requested:   nonEmptyIntMap(reqMap),
			Available:   nonEmptyIntMap(availMap),
			GPULabels:   labels,
			Taints:      nodeTaints(n),
		})
	}
	return out
}

func nonEmptyIntMap(m map[string]int64) map[string]int64 {
	if len(m) == 0 {
		return nil
	}
	return m
}

func filterGPUDaemonSets(daemonSets []appsv1.DaemonSet) []gpuDaemonSetSummary {
	var out []gpuDaemonSetSummary
	for i := range daemonSets {
		ds := &daemonSets[i]
		if !isGPUDaemonSetName(ds.Name) {
			continue
		}
		out = append(out, gpuDaemonSetSummary{
			Namespace:   ds.Namespace,
			Name:        ds.Name,
			Desired:     ds.Status.DesiredNumberScheduled,
			Ready:       ds.Status.NumberReady,
			Unavailable: ds.Status.NumberUnavailable,
		})
	}
	return out
}

func isGPUResource(name string) bool {
	return name == "nvidia.com/gpu" ||
		name == "amd.com/gpu" ||
		name == "intel.com/gpu" ||
		name == "habana.ai/gaudi" ||
		strings.HasPrefix(name, "nvidia.com/mig-") ||
		strings.HasSuffix(name, "/gpu")
}

func extractGPUResources(rl corev1.ResourceList) map[string]int64 {
	var out map[string]int64
	for k, v := range rl {
		name := string(k)
		if !isGPUResource(name) {
			continue
		}
		if out == nil {
			out = make(map[string]int64)
		}
		out[name] += v.Value()
	}
	return out
}

func podGPURequests(p *corev1.Pod) map[string]int64 {
	// Effective Kubernetes pod request for an extended resource is max(sum(containers), max(initContainers)).
	containerSum := make(map[string]int64)
	for i := range p.Spec.Containers {
		addMaxResource(containerSum, p.Spec.Containers[i].Resources, false)
	}
	initMax := make(map[string]int64)
	for i := range p.Spec.InitContainers {
		addMaxResource(initMax, p.Spec.InitContainers[i].Resources, true)
	}
	for k, v := range initMax {
		if v > containerSum[k] {
			containerSum[k] = v
		}
	}
	return containerSum
}

func addMaxResource(dst map[string]int64, reqs corev1.ResourceRequirements, takeMax bool) {
	// For each resource key, check Requests first and fall back to Limits when Requests omits an extended resource.
	seen := make(map[string]struct{})
	for _, list := range []corev1.ResourceList{reqs.Requests, reqs.Limits} {
		for k, q := range list {
			name := string(k)
			if !isGPUResource(name) {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			val := q.Value()
			if val <= 0 {
				continue
			}
			if takeMax {
				if val > dst[name] {
					dst[name] = val
				}
			} else {
				dst[name] += val
			}
		}
	}
}

func filterGPULabels(labels map[string]string) map[string]string {
	var out map[string]string
	for k, v := range labels {
		if !isGPULabelKey(k) {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[tools.ScrubRedact(k)] = tools.ScrubRedact(v)
	}
	return out
}

func isGPULabelKey(k string) bool {
	return strings.HasPrefix(k, "nvidia.com/") ||
		strings.HasPrefix(k, "amd.com/") ||
		strings.HasPrefix(k, "intel.com/") ||
		strings.HasPrefix(k, "habana.ai/") ||
		k == "cloud.google.com/gke-accelerator" ||
		k == "accelerator"
}

func isGPUDaemonSetName(name string) bool {
	lower := strings.ToLower(name)
	for _, sub := range []string{
		"nvidia", "dcgm", "gpu-operator", "gpu-feature-discovery",
		"amd-gpu", "intel-gpu", "habana", "node-problem-detector",
	} {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

func podScheduledMessage(p *corev1.Pod) string {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
			if c.Message != "" {
				return c.Message
			}
			return c.Reason
		}
	}
	return ""
}

func podUnhealthyDetail(p *corev1.Pod) (string, *int32, bool) {
	if p.Status.Phase == corev1.PodFailed {
		reason := p.Status.Reason
		if reason == "" {
			reason = p.Status.Message
		}
		var code *int32
		for i := range p.Status.ContainerStatuses {
			if t := p.Status.ContainerStatuses[i].State.Terminated; t != nil && t.ExitCode != 0 {
				c := t.ExitCode
				code = &c
				if reason == "" {
					reason = t.Reason
				}
				break
			}
		}
		return reason, code, true
	}

	for _, csList := range [][]corev1.ContainerStatus{p.Status.InitContainerStatuses, p.Status.ContainerStatuses} {
		for i := range csList {
			cs := &csList[i]
			if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
				var code *int32
				if cs.LastTerminationState.Terminated != nil {
					c := cs.LastTerminationState.Terminated.ExitCode
					code = &c
				}
				return cs.State.Waiting.Reason, code, true
			}
			if cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0 {
				c := cs.State.Terminated.ExitCode
				return cs.State.Terminated.Reason, &c, true
			}
			if cs.State.Running != nil && !cs.Ready {
				return "NotReady", nil, true
			}
		}
	}
	return "", nil, false
}
