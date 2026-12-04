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
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/devops-thiago/opsllama/internal/tools"
)

// ListUnhealthyPodsArgs holds the arguments for the k8s_list_unhealthy_pods tool.
type ListUnhealthyPodsArgs struct {
	Namespace string `json:"namespace"`
	Limit     int    `json:"limit,omitempty"`
	Cluster   string `json:"cluster,omitempty"`
}

// podPageSize is the Kubernetes API list chunk size used for server-side
// pagination. It is independent of the tool-level result limit (a.Limit),
// which only caps how many matching pods are returned to the caller.
const podPageSize = 500

// ListUnhealthyPodsTool implements tools.Tool for k8s_list_unhealthy_pods.
type ListUnhealthyPodsTool struct{}

// Name returns the tool identifier.
func (ListUnhealthyPodsTool) Name() string { return "k8s_list_unhealthy_pods" }

// Description returns a short summary for the model.
func (ListUnhealthyPodsTool) Description() string {
	return "List pods that are not Running/Succeeded: CrashLoopBackOff, ImagePullBackOff, Pending, Failed, OOMKilled, etc."
}

// Schema returns the JSON Schema for the tool's arguments.
func (ListUnhealthyPodsTool) Schema() json.RawMessage {
	return json.RawMessage(schemaListUnhealthyPods)
}

// Validate parses and validates raw JSON arguments.
func (ListUnhealthyPodsTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	a, env := unmarshalArgs[ListUnhealthyPodsArgs](raw)
	if env != nil {
		return nil, env
	}
	if env := validateOptionalNamespaceAndLimit(a.Namespace, &a.Limit, 50, podPageSize); env != nil {
		return nil, env
	}
	if env := validateOptionalClusterName(a.Cluster); env != nil {
		return nil, env
	}
	return a, nil
}

// Execute runs the tool and returns an envelope.
func (t ListUnhealthyPodsTool) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	a := args.(ListUnhealthyPodsArgs)
	deps, env := deps.ForCluster(a.Cluster)
	if env != nil {
		return *env, nil
	}
	unhealthy, err := collectUnhealthyPods(ctx, deps.Kube, a.Namespace, a.Limit)
	if err != nil {
		return tools.TryMapKubeError(err)
	}
	data, truncated := tools.TruncateForModel(unhealthy, deps.Limits.MaxToolBytes)
	sumText := fmt.Sprintf("%d unhealthy pod(s) found in namespace %q", len(unhealthy), coalesceNS(a.Namespace))
	if truncated {
		sumText += " (output truncated to byte limit; not all pods shown)"
	}
	return tools.Envelope{Outcome: tools.OutcomeOK, Summary: sumText, Data: data, Truncated: truncated}, nil
}

// collectUnhealthyPods pages through pods in ns and returns up to limit unhealthy summaries.
func collectUnhealthyPods(ctx context.Context, kube kubernetes.Interface, ns string, limit int) ([]podSummary, error) {
	opts := metav1.ListOptions{Limit: podPageSize}
	unhealthy := make([]podSummary, 0, limit)
	for {
		page, err := kube.CoreV1().Pods(ns).List(ctx, opts)
		if err != nil {
			return nil, err
		}
		var done bool
		unhealthy, done = appendUnhealthyPods(unhealthy, page.Items, limit)
		if done || page.Continue == "" || len(unhealthy) >= limit {
			break
		}
		opts.Continue = page.Continue
	}
	return unhealthy, nil
}

// appendUnhealthyPods appends unhealthy summaries from items to dst, stopping
// once limit is reached. The returned bool reports whether the limit was hit.
func appendUnhealthyPods(dst []podSummary, items []corev1.Pod, limit int) ([]podSummary, bool) {
	for i := range items {
		s := podHealthSummary(&items[i])
		if s == nil {
			continue
		}
		dst = append(dst, *s)
		if len(dst) >= limit {
			return dst, true
		}
	}
	return dst, false
}

// ListRestartedPodsArgs holds the arguments for the k8s_list_restarted_pods tool.
type ListRestartedPodsArgs struct {
	Namespace    string `json:"namespace"`
	MinRestarts  int    `json:"min_restarts,omitempty"`
	SinceMinutes int    `json:"since_minutes,omitempty"`
	Limit        int    `json:"limit,omitempty"`
	Cluster      string `json:"cluster,omitempty"`
}

// ListRestartedPodsTool implements tools.Tool for k8s_list_restarted_pods.
type ListRestartedPodsTool struct{}

// Name returns the tool identifier.
func (ListRestartedPodsTool) Name() string { return "k8s_list_restarted_pods" }

// Description returns a short summary for the model.
func (ListRestartedPodsTool) Description() string {
	return "List pods/containers that have restarted, including restart count, last termination reason, exit code, and time."
}

// Schema returns the JSON Schema for the tool's arguments.
func (ListRestartedPodsTool) Schema() json.RawMessage {
	return json.RawMessage(schemaListRestartedPods)
}

// Validate parses and validates raw JSON arguments.
func (ListRestartedPodsTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	a, env := unmarshalArgs[ListRestartedPodsArgs](raw)
	if env != nil {
		return nil, env
	}
	if env := validateOptionalNamespaceAndLimit(a.Namespace, &a.Limit, 50, podPageSize); env != nil {
		return nil, env
	}
	if env := validateOptionalClusterName(a.Cluster); env != nil {
		return nil, env
	}
	if a.MinRestarts <= 0 {
		a.MinRestarts = 1
	}
	if a.SinceMinutes < 0 {
		a.SinceMinutes = 0
	}
	return a, nil
}

// Execute runs the tool and returns an envelope.
func (t ListRestartedPodsTool) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	a := args.(ListRestartedPodsArgs)
	deps, env := deps.ForCluster(a.Cluster)
	if env != nil {
		return *env, nil
	}
	var opts metav1.ListOptions
	opts.Limit = podPageSize
	cutoff := restartCutoff(deps.Clock, a.SinceMinutes)
	var results []restartedContainer
	for {
		remaining := a.Limit - len(results)
		page, err := deps.Kube.CoreV1().Pods(a.Namespace).List(ctx, opts)
		if err != nil {
			return tools.TryMapKubeError(err)
		}
		results = append(results, collectRestartedContainers(page.Items, a.MinRestarts, remaining, cutoff)...)
		if page.Continue == "" || len(results) >= a.Limit {
			break
		}
		opts.Continue = page.Continue
	}
	data, truncated := tools.TruncateForModel(results, deps.Limits.MaxToolBytes)
	sum := fmt.Sprintf("%d container(s) with ≥%d restarts found", len(results), a.MinRestarts)
	if truncated {
		sum += tools.OutputTruncatedSuffix
	}
	return tools.Envelope{Outcome: tools.OutcomeOK, Summary: sum, Data: data, Truncated: truncated}, nil
}

// restartCutoff returns the earliest LastFinished timestamp a restart must
// have to be reported. Zero means "no time filter".
func restartCutoff(clock tools.Clocker, sinceMinutes int) time.Time {
	if sinceMinutes <= 0 {
		return time.Time{}
	}
	return clock.Now().Add(-time.Duration(sinceMinutes) * time.Minute)
}

// collectRestartedContainers walks every container in `pods` and produces a
// restartedContainer entry for any with at least `minRestarts` and a recent-
// enough LastFinished. Stops early once `limit` entries are gathered.
func collectRestartedContainers(pods []corev1.Pod, minRestarts, limit int, cutoff time.Time) []restartedContainer {
	out := make([]restartedContainer, 0, limit)
	for i := range pods {
		p := &pods[i]
		for _, cs := range append(p.Status.ContainerStatuses, p.Status.InitContainerStatuses...) {
			rc, ok := buildRestartedContainer(p, cs, minRestarts, cutoff)
			if !ok {
				continue
			}
			out = append(out, rc)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

// buildRestartedContainer constructs one entry from a container status, or
// returns ok=false when the container should be skipped (too few restarts or
// LastFinished older than the cutoff).
func buildRestartedContainer(
	p *corev1.Pod, cs corev1.ContainerStatus, minRestarts int, cutoff time.Time,
) (restartedContainer, bool) {
	if int(cs.RestartCount) < minRestarts {
		return restartedContainer{}, false
	}
	lastReason, lastMsg, exitCode, lastFinished := lastTerminationFields(cs)
	if !cutoff.IsZero() && lastFinished != nil && lastFinished.Before(cutoff) {
		return restartedContainer{}, false
	}
	return restartedContainer{
		Namespace:    p.Namespace,
		Pod:          p.Name,
		Container:    cs.Name,
		RestartCount: cs.RestartCount,
		LastReason:   lastReason,
		LastMessage:  lastMsg,
		ExitCode:     exitCode,
		LastFinished: lastFinished,
		OwnerKind:    ownerKind(p),
		OwnerName:    ownerName(p),
	}, true
}

// lastTerminationFields extracts the LastTerminationState fields, or zero
// values when the container has never terminated.
func lastTerminationFields(cs corev1.ContainerStatus) (reason, message string, exitCode int32, finished *time.Time) {
	if cs.LastTerminationState.Terminated == nil {
		return "", "", 0, nil
	}
	t := cs.LastTerminationState.Terminated
	ft := t.FinishedAt.Time
	return t.Reason, t.Message, t.ExitCode, &ft
}

// GetPodArgs holds the arguments for the k8s_get_pod tool.
type GetPodArgs struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Cluster   string `json:"cluster,omitempty"`
}

// GetPodTool implements tools.Tool for k8s_get_pod.
type GetPodTool struct{}

// Name returns the tool identifier.
func (GetPodTool) Name() string { return "k8s_get_pod" }

// Description returns a short summary for the model.
func (GetPodTool) Description() string {
	return "Get detailed status of a specific pod including container states, requests/limits, probes, security_context, runtime_class_name, node_selector, and tolerations."
}

// Schema returns the JSON Schema for the tool's arguments.
func (GetPodTool) Schema() json.RawMessage {
	return json.RawMessage(schemaNamespaceNameRequired)
}

// Validate parses and validates raw JSON arguments.
func (GetPodTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	a, env := unmarshalArgs[GetPodArgs](raw)
	if env != nil {
		return nil, env
	}
	if env := validateRequiredNamespaceAndName(a.Namespace, a.Name); env != nil {
		return nil, env
	}
	if env := validateOptionalClusterName(a.Cluster); env != nil {
		return nil, env
	}
	return a, nil
}

// Execute runs the tool and returns an envelope.
func (GetPodTool) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	a := args.(GetPodArgs)
	deps, env := deps.ForCluster(a.Cluster)
	if env != nil {
		return *env, nil
	}
	pod, err := deps.Kube.CoreV1().Pods(a.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
	if err != nil {
		return tools.TryMapKubeError(err)
	}
	data, _ := json.Marshal(podDetail(pod))
	return tools.Envelope{
		Outcome: tools.OutcomeOK,
		Summary: fmt.Sprintf("Pod %s/%s phase=%s", a.Namespace, a.Name, pod.Status.Phase),
		Data:    json.RawMessage(data),
	}, nil
}

// GetPodLogsArgs holds the arguments for the k8s_get_pod_logs tool.
type GetPodLogsArgs struct {
	Namespace    string `json:"namespace"`
	Pod          string `json:"pod"`
	Container    string `json:"container,omitempty"`
	TailLines    int64  `json:"tail_lines,omitempty"`
	SinceSeconds int64  `json:"since_seconds,omitempty"`
	Previous     bool   `json:"previous,omitempty"`
	Cluster      string `json:"cluster,omitempty"`
}

// GetPodLogsTool implements tools.Tool for k8s_get_pod_logs.
type GetPodLogsTool struct{}

// Name returns the tool identifier.
func (GetPodLogsTool) Name() string { return "k8s_get_pod_logs" }

// MaxOutputHint returns the log-output category marker. EffectiveMaxOutputHint
// applies runtime MaxLogBytes, ScrubRedact expansion, and JSON marshaling overhead.
func (GetPodLogsTool) MaxOutputHint() int { return tools.OutputHintCategoryLog }

// Description returns a short summary for the model.
func (GetPodLogsTool) Description() string {
	return "Fetch bounded pod logs. Optionally set tail_lines (default 100) or since_seconds. Set previous=true to get logs from a restarted container."
}

// Schema returns the JSON Schema for the tool's arguments.
func (GetPodLogsTool) Schema() json.RawMessage {
	return json.RawMessage(schemaGetPodLogs)
}

// Validate parses and validates raw JSON arguments.
func (GetPodLogsTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	a, env := unmarshalArgs[GetPodLogsArgs](raw)
	if env != nil {
		return nil, env
	}
	if env := validateRequiredNamespacePodOptionalContainer(a.Namespace, a.Pod, a.Container); env != nil {
		return nil, env
	}
	if env := validateOptionalClusterName(a.Cluster); env != nil {
		return nil, env
	}
	if a.TailLines <= 0 && a.SinceSeconds <= 0 {
		a.TailLines = 100 // default to last 100 lines to stay bounded
	}
	if a.TailLines > 500 {
		a.TailLines = 500
	}
	return a, nil
}

// Execute runs the tool and returns an envelope.
func (GetPodLogsTool) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	a := args.(GetPodLogsArgs)
	deps, env := deps.ForCluster(a.Cluster)
	if env != nil {
		return *env, nil
	}
	opts := &corev1.PodLogOptions{
		Container: a.Container,
		Previous:  a.Previous,
	}
	if a.TailLines > 0 {
		opts.TailLines = &a.TailLines
	}
	if a.SinceSeconds > 0 {
		opts.SinceSeconds = &a.SinceSeconds
	}
	req := deps.Kube.CoreV1().Pods(a.Namespace).GetLogs(a.Pod, opts)
	stream, err := req.Stream(ctx)
	if err != nil {
		return tools.TryMapKubeError(err)
	}
	defer func() {
		if cerr := stream.Close(); cerr != nil {
			if deps.Logger != nil {
				deps.Logger.WarnContext(ctx, "close stream", "error", cerr)
			}
		}
	}()

	maxBytes := deps.Limits.MaxLogBytes
	if maxBytes <= 0 {
		maxBytes = 256 * 1024
	}
	content, truncated, err := readBoundedStream(stream, maxBytes)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return tools.Envelope{}, err
	}
	if err != nil {
		return tools.Envelope{
			Outcome:   tools.OutcomeError,
			Summary:   fmt.Sprintf("failed to read log stream for %s/%s", a.Namespace, a.Pod),
			Error:     tools.ScrubRedact(err.Error()),
			Retryable: true,
		}, nil
	}
	text := tools.ScrubRedact(content)
	prevLabel := ""
	if a.Previous {
		prevLabel = " (previous instance)"
	}
	sum := fmt.Sprintf("Logs for %s/%s%s container=%q", a.Namespace, a.Pod, prevLabel, a.Container)
	if a.Previous && strings.TrimSpace(text) == "" {
		sum += " (no previous container logs found; try previous=false if the container is currently terminated)"
	}
	if truncated {
		sum += " (truncated to byte limit; earliest lines omitted)"
	}
	data, _ := json.Marshal(text)
	return tools.Envelope{Outcome: tools.OutcomeOK, Summary: sum, Data: json.RawMessage(data), Truncated: truncated}, nil
}

type podSummary struct {
	Namespace  string           `json:"namespace"`
	Name       string           `json:"name"`
	Phase      string           `json:"phase"`
	Reason     string           `json:"reason,omitempty"`
	Containers []containerIssue `json:"containers,omitempty"`
}

type containerIssue struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

type restartedContainer struct {
	Namespace    string     `json:"namespace"`
	Pod          string     `json:"pod"`
	Container    string     `json:"container"`
	RestartCount int32      `json:"restart_count"`
	LastReason   string     `json:"last_reason,omitempty"`
	LastMessage  string     `json:"last_message,omitempty"`
	ExitCode     int32      `json:"exit_code"`
	LastFinished *time.Time `json:"last_finished,omitempty"`
	OwnerKind    string     `json:"owner_kind,omitempty"`
	OwnerName    string     `json:"owner_name,omitempty"`
}

func podHealthSummary(p *corev1.Pod) *podSummary {
	switch p.Status.Phase {
	case corev1.PodRunning, corev1.PodSucceeded, corev1.PodFailed, corev1.PodPending:
	case corev1.PodUnknown:
		// Unknown is unhealthy — report it immediately without a container check.
		return &podSummary{
			Namespace: p.Namespace,
			Name:      p.Name,
			Phase:     string(corev1.PodUnknown),
			Reason:    p.Status.Reason,
		}
	default:
		return nil
	}
	s := &podSummary{Namespace: p.Namespace, Name: p.Name, Phase: string(p.Status.Phase), Reason: p.Status.Reason}
	for _, cs := range append(p.Status.ContainerStatuses, p.Status.InitContainerStatuses...) {
		if w := cs.State.Waiting; w != nil {
			switch w.Reason {
			case "CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull", "OOMKilled",
				"CreateContainerConfigError", "InvalidImageName", "RunContainerError":
				s.Containers = append(s.Containers, containerIssue{Name: cs.Name, State: "waiting", Reason: w.Reason})
			}
		}
		if t := cs.State.Terminated; t != nil && t.ExitCode != 0 {
			s.Containers = append(s.Containers, containerIssue{Name: cs.Name, State: "terminated", Reason: t.Reason})
		}
	}
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Running != nil && !cs.Ready {
			s.Containers = append(s.Containers, containerIssue{Name: cs.Name, State: "running", Reason: "NotReady"})
		}
	}
	if len(s.Containers) == 0 && (s.Phase == string(corev1.PodRunning) || s.Phase == string(corev1.PodSucceeded)) {
		return nil
	}
	return s
}

type podToleration struct {
	Key      string `json:"key,omitempty"`
	Operator string `json:"operator,omitempty"`
	Value    string `json:"value,omitempty"`
	Effect   string `json:"effect,omitempty"`
}

func summarizeTolerations(in []corev1.Toleration) []podToleration {
	if len(in) == 0 {
		return nil
	}
	out := make([]podToleration, 0, len(in))
	for _, tol := range in {
		out = append(out, podToleration{
			Key:      tools.ScrubRedact(tol.Key),
			Operator: string(tol.Operator),
			Value:    tools.ScrubRedact(tol.Value),
			Effect:   string(tol.Effect),
		})
	}
	return out
}

type podDetailView struct {
	Namespace        string            `json:"namespace"`
	Name             string            `json:"name"`
	Phase            string            `json:"phase"`
	NodeName         string            `json:"node_name,omitempty"`
	RuntimeClassName string            `json:"runtime_class_name,omitempty"`
	NodeSelector     map[string]string `json:"node_selector,omitempty"`
	Tolerations      []podToleration   `json:"tolerations,omitempty"`
	HasAffinity      bool              `json:"has_affinity,omitempty"`
	Containers       []csDetail        `json:"containers"`
}

type containerSecCtx struct {
	RunAsNonRoot   *bool  `json:"run_as_non_root,omitempty"`
	RunAsUser      *int64 `json:"run_as_user,omitempty"`
	ReadOnlyRootFS *bool  `json:"read_only_root_fs,omitempty"`
	Privileged     *bool  `json:"privileged,omitempty"`
}

type csDetail struct {
	Name            string            `json:"name"`
	Image           string            `json:"image,omitempty"`
	Init            bool              `json:"init,omitempty"`
	Ready           bool              `json:"ready"`
	RestartCount    int32             `json:"restart_count"`
	State           string            `json:"state"`
	Reason          string            `json:"reason,omitempty"`
	ExitCode        *int32            `json:"exit_code,omitempty"`
	LastReason      string            `json:"last_reason,omitempty"`
	LastExitCode    *int32            `json:"last_exit_code,omitempty"`
	Requests        map[string]string `json:"requests,omitempty"`
	Limits          map[string]string `json:"limits,omitempty"`
	LivenessProbe   string            `json:"liveness_probe,omitempty"`
	ReadinessProbe  string            `json:"readiness_probe,omitempty"`
	StartupProbe    string            `json:"startup_probe,omitempty"`
	SecurityContext *containerSecCtx  `json:"security_context,omitempty"`
}

func podDetail(p *corev1.Pod) podDetailView {
	v := podDetailView{
		Namespace:    p.Namespace,
		Name:         p.Name,
		Phase:        string(p.Status.Phase),
		NodeName:     p.Spec.NodeName,
		NodeSelector: scrubbedStringMap(p.Spec.NodeSelector),
		Tolerations:  summarizeTolerations(p.Spec.Tolerations),
		HasAffinity:  p.Spec.Affinity != nil,
	}
	if p.Spec.RuntimeClassName != nil {
		v.RuntimeClassName = *p.Spec.RuntimeClassName
	}

	statuses := make(map[string]corev1.ContainerStatus, len(p.Status.ContainerStatuses)+len(p.Status.InitContainerStatuses))
	for _, cs := range p.Status.ContainerStatuses {
		statuses[cs.Name] = cs
	}
	for _, cs := range p.Status.InitContainerStatuses {
		statuses[cs.Name] = cs
	}

	seen := make(map[string]bool, len(p.Spec.Containers)+len(p.Spec.InitContainers))
	appendSpec := func(c corev1.Container, isInit bool) {
		seen[c.Name] = true
		d := csDetail{
			Name:            c.Name,
			Image:           c.Image,
			Init:            isInit,
			Requests:        resourceMap(c.Resources.Requests),
			Limits:          resourceMap(c.Resources.Limits),
			LivenessProbe:   summarizeProbe(c.LivenessProbe),
			ReadinessProbe:  summarizeProbe(c.ReadinessProbe),
			StartupProbe:    summarizeProbe(c.StartupProbe),
			SecurityContext: summarizeSecCtx(p.Spec.SecurityContext, c.SecurityContext),
		}
		if cs, ok := statuses[c.Name]; ok {
			applyContainerStatus(&d, cs)
		} else {
			d.State = "pending"
		}
		v.Containers = append(v.Containers, d)
	}

	for _, c := range p.Spec.InitContainers {
		appendSpec(c, true)
	}
	for _, c := range p.Spec.Containers {
		appendSpec(c, false)
	}
	for _, cs := range append(p.Status.ContainerStatuses, p.Status.InitContainerStatuses...) {
		if seen[cs.Name] {
			continue
		}
		d := csDetail{Name: cs.Name}
		applyContainerStatus(&d, cs)
		v.Containers = append(v.Containers, d)
	}
	return v
}

func applyContainerStatus(d *csDetail, cs corev1.ContainerStatus) {
	d.Ready = cs.Ready
	d.RestartCount = cs.RestartCount
	switch {
	case cs.State.Running != nil:
		d.State = "running"
	case cs.State.Waiting != nil:
		d.State = "waiting"
		d.Reason = cs.State.Waiting.Reason
	case cs.State.Terminated != nil:
		d.State = "terminated"
		d.Reason = cs.State.Terminated.Reason
		d.ExitCode = &cs.State.Terminated.ExitCode
	}
	if cs.LastTerminationState.Terminated != nil {
		d.LastReason = cs.LastTerminationState.Terminated.Reason
		d.LastExitCode = &cs.LastTerminationState.Terminated.ExitCode
	}
}

const maxProbeSummaryBytes = 120

func summarizeProbe(p *corev1.Probe) string {
	if p == nil {
		return ""
	}
	var desc string
	switch {
	case p.Exec != nil:
		desc = "exec: " + strings.Join(p.Exec.Command, " ")
	case p.HTTPGet != nil:
		scheme := strings.ToLower(string(p.HTTPGet.Scheme))
		if scheme == "" {
			scheme = "http"
		}
		desc = fmt.Sprintf("http: %s:%s%s", scheme, p.HTTPGet.Port.String(), p.HTTPGet.Path)
	case p.TCPSocket != nil:
		desc = "tcp: " + p.TCPSocket.Port.String()
	case p.GRPC != nil:
		desc = fmt.Sprintf("grpc: %d", p.GRPC.Port)
	default:
		return ""
	}
	desc = tools.ScrubRedact(desc)
	if len(desc) > maxProbeSummaryBytes {
		desc = desc[:maxProbeSummaryBytes-3] + "..."
	}
	return desc
}

func summarizeSecCtx(podSC *corev1.PodSecurityContext, sc *corev1.SecurityContext) *containerSecCtx {
	var out containerSecCtx
	if podSC != nil {
		out.RunAsNonRoot = podSC.RunAsNonRoot
		out.RunAsUser = podSC.RunAsUser
	}
	if sc != nil {
		if sc.RunAsNonRoot != nil {
			out.RunAsNonRoot = sc.RunAsNonRoot
		}
		if sc.RunAsUser != nil {
			out.RunAsUser = sc.RunAsUser
		}
		out.ReadOnlyRootFS = sc.ReadOnlyRootFilesystem
		out.Privileged = sc.Privileged
	}
	if out.RunAsNonRoot == nil && out.RunAsUser == nil && out.ReadOnlyRootFS == nil && out.Privileged == nil {
		return nil
	}
	return &out
}

func ownerKind(p *corev1.Pod) string {
	if len(p.OwnerReferences) > 0 {
		return p.OwnerReferences[0].Kind
	}
	return ""
}

func ownerName(p *corev1.Pod) string {
	if len(p.OwnerReferences) > 0 {
		return p.OwnerReferences[0].Name
	}
	return ""
}

func coalesceNS(ns string) string {
	if ns == "" {
		return "all"
	}
	return ns
}
