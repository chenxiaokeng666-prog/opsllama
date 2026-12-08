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
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"

	"github.com/devops-thiago/opsllama/internal/agent"
	"github.com/devops-thiago/opsllama/internal/guard"
	"github.com/devops-thiago/opsllama/internal/ollama"
	"github.com/devops-thiago/opsllama/internal/prompt"
	"github.com/devops-thiago/opsllama/internal/registry"
	"github.com/devops-thiago/opsllama/internal/skills"
	"github.com/devops-thiago/opsllama/internal/testfakes"
	"github.com/devops-thiago/opsllama/internal/tools"
)

type recordedSkillCall struct {
	Name    string
	Outcome tools.Outcome
}

type readSkillSpy struct {
	inner skills.ReadSkillTool
	mu    sync.Mutex
	calls []recordedSkillCall
}

func (s *readSkillSpy) Name() string        { return s.inner.Name() }
func (s *readSkillSpy) Description() string { return s.inner.Description() }
func (s *readSkillSpy) Schema() json.RawMessage {
	return s.inner.Schema()
}
func (s *readSkillSpy) MaxOutputHint() int { return s.inner.MaxOutputHint() }
func (s *readSkillSpy) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	return s.inner.Validate(raw)
}

func (s *readSkillSpy) Execute(ctx context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	env, err := s.inner.Execute(ctx, args, deps)
	a := args.(skills.ReadSkillArgs)
	s.mu.Lock()
	s.calls = append(s.calls, recordedSkillCall{
		Name:    a.Name,
		Outcome: env.Outcome,
	})
	s.mu.Unlock()
	return env, err
}

func (s *readSkillSpy) snapshot() []recordedSkillCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]recordedSkillCall, len(s.calls))
	copy(out, s.calls)
	return out
}

type liveSkillScenario struct {
	name          string
	namespace     string
	prompt        string
	expectedSkill string
	objects       func() []runtime.Object
}

func TestLiveOllama_SkillLoading(t *testing.T) {
	if os.Getenv("OPSLLAMA_LIVE_OLLAMA_TEST") == "" {
		t.Skip("set OPSLLAMA_LIVE_OLLAMA_TEST=1 to run live Ollama skill-loading test")
	}

	model := os.Getenv("OPSLLAMA_TEST_MODEL")
	if model == "" {
		model = "qwen4:35b-a3b-q4_K_M"
	}

	cat, err := skills.Discover([]string{filepath.Join("..", "..", "examples", "skills")})
	require.NoError(t, err)
	require.Equal(t, 7, cat.Len())

	client, err := ollama.New(model, ollama.Options{
		NumCtx:     131072,
		NumPredict: 8192,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	})
	require.NoError(t, client.Ping(context.Background()))

	sysPrompt := prompt.SystemPrompt + cat.PromptSection()
	for _, sc := range liveSkillScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			runLiveSkillScenario(t, client, cat, sysPrompt, sc)
		})
	}
}

func runLiveSkillScenario(
	t *testing.T,
	client *ollama.Client,
	cat *skills.Catalog,
	sysPrompt string,
	sc liveSkillScenario,
) {
	t.Helper()

	spy := &readSkillSpy{inner: skills.NewReadSkillTool(cat)}
	reg := tools.NewRegistry()
	registry.RegisterStandard(reg, registry.StandardOptions{})
	reg.Register(spy)

	logger, logBuf := testfakes.NewCaptureLogger()
	deps := tools.Deps{
		Kube:    k8sfake.NewSimpleClientset(sc.objects()...),
		Metrics: metricsfake.NewSimpleClientset(),
		Target:  tools.Target{Cluster: "live-skill-eval", Namespace: sc.namespace},
		Limits:  tools.Limits{MaxToolBytes: 64 * 1024, MaxLogBytes: 256 * 1024, MaxItems: 100},
		Clock:   tools.RealClocker{},
		State:   &tools.ToolState{},
		Audit:   &testfakes.CaptureAudit{},
		Logger:  logger,
	}

	budget := guard.DefaultBudget()
	budget.MaxWallClock = 3 * time.Minute

	cfg := agent.RunConfig{
		Task:         sc.prompt,
		SystemPrompt: sysPrompt,
		Budget:       budget,
		Out:          io.Discard,
		Logger:       logger,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	report, err := agent.Run(ctx, cfg, client, reg, deps)
	require.NoError(t, err)

	calls := spy.snapshot()
	t.Logf("model=%s scenario=%s read_skill_calls=%+v evidence=%d status=%s summary=%q",
		client.Model(), sc.name, calls, len(report.Evidence), report.Status, report.Summary)

	matchedOK := false
	for _, c := range calls {
		if c.Name == sc.expectedSkill && c.Outcome == tools.OutcomeOK {
			matchedOK = true
			break
		}
	}
	if !matchedOK {
		for _, rec := range logBuf.Records() {
			t.Logf("log level=%s msg=%q attrs=%+v", rec.Level, rec.Message, rec.Attrs)
		}
	}
	require.True(t, matchedOK, "expected read_skill(%q) with OutcomeOK; got calls=%+v", sc.expectedSkill, calls)
}

func liveSkillScenarios() []liveSkillScenario {
	return []liveSkillScenario{
		{
			name:          "crashloop-oom-triage",
			namespace:     "prod",
			prompt:        "Investigate why pod checkout-api-7b89c-x9z2k in namespace prod is in CrashLoopBackOff with exit code 137 / OOMKilled.",
			expectedSkill: "crashloop-oom-triage",
			objects: func() []runtime.Object {
				return []runtime.Object{
					healthyNode("worker-1"),
					&corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "checkout-api-7b89c-x9z2k",
							Namespace: "prod",
							Labels:    map[string]string{"app": "checkout-api"},
						},
						Spec: corev1.PodSpec{
							NodeName: "worker-1",
							Containers: []corev1.Container{{
								Name:  "api",
								Image: "ghcr.io/opsllama/checkout:v1.2.0",
								Resources: corev1.ResourceRequirements{
									Limits: corev1.ResourceList{
										corev1.ResourceMemory: resource.MustParse("512Mi"),
									},
								},
							}},
						},
						Status: corev1.PodStatus{
							Phase: corev1.PodRunning,
							ContainerStatuses: []corev1.ContainerStatus{{
								Name:         "api",
								Ready:        false,
								RestartCount: 6,
								State: corev1.ContainerState{
									Waiting: &corev1.ContainerStateWaiting{
										Reason:  "CrashLoopBackOff",
										Message: "back-off 2m40s restarting failed container=api",
									},
								},
								LastTerminationState: corev1.ContainerState{
									Terminated: &corev1.ContainerStateTerminated{
										ExitCode: 137,
										Reason:   "OOMKilled",
									},
								},
							}},
						},
					},
					warningEvent("prod", "Pod", "checkout-api-7b89c-x9z2k", "BackOff", "Back-off restarting failed container api (OOMKilled exit 137)"),
				}
			},
		},
		{
			name:          "pending-pod-scheduling",
			namespace:     "ml-train",
			prompt:        "Investigate why pod trainer-0 in namespace ml-train is stuck Pending and won't schedule.",
			expectedSkill: "pending-pod-scheduling",
			objects: func() []runtime.Object {
				return []runtime.Object{
					healthyNode("worker-1"),
					&corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "trainer-0",
							Namespace: "ml-train",
						},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{{
								Name:  "trainer",
								Image: "ghcr.io/opsllama/trainer:v1",
							}},
							Volumes: []corev1.Volume{{
								Name: "data",
								VolumeSource: corev1.VolumeSource{
									PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "dataset-pvc"},
								},
							}},
						},
						Status: corev1.PodStatus{
							Phase: corev1.PodPending,
							Conditions: []corev1.PodCondition{{
								Type:    corev1.PodScheduled,
								Status:  corev1.ConditionFalse,
								Reason:  "Unschedulable",
								Message: `0/2 nodes are available: persistentvolumeclaim "dataset-pvc" not bound; pod quota exceeded.`,
							}},
						},
					},
					&corev1.PersistentVolumeClaim{
						ObjectMeta: metav1.ObjectMeta{Name: "dataset-pvc", Namespace: "ml-train"},
						Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
					},
					&corev1.ResourceQuota{
						ObjectMeta: metav1.ObjectMeta{Name: "ml-quota", Namespace: "ml-train"},
						Status: corev1.ResourceQuotaStatus{
							Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("4")},
							Used: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("4")},
						},
					},
					warningEvent("ml-train", "Pod", "trainer-0", "FailedScheduling", `0/2 nodes are available: persistentvolumeclaim "dataset-pvc" not bound`),
				}
			},
		},
		{
			name:          "service-5xx-endpoints",
			namespace:     "payments",
			prompt:        "Service payments-api in namespace payments is returning 503 errors with empty endpoints. Find the root cause.",
			expectedSkill: "service-5xx-endpoints",
			objects: func() []runtime.Object {
				notReady := false
				return []runtime.Object{
					healthyNode("worker-1"),
					&corev1.Service{
						ObjectMeta: metav1.ObjectMeta{Name: "payments-api", Namespace: "payments"},
						Spec: corev1.ServiceSpec{
							Selector: map[string]string{"app": "payments-api"},
							Ports: []corev1.ServicePort{{
								Name:       "http",
								Port:       80,
								TargetPort: intstr.FromInt32(8080),
							}},
						},
					},
					&discoveryv1.EndpointSlice{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "payments-api-abcde",
							Namespace: "payments",
							Labels:    map[string]string{discoveryv1.LabelServiceName: "payments-api"},
						},
						AddressType: discoveryv1.AddressTypeIPv4,
						Endpoints: []discoveryv1.Endpoint{{
							Addresses:  []string{"10.244.0.18"},
							Conditions: discoveryv1.EndpointConditions{Ready: &notReady},
						}},
					},
					&corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "payments-api-6d8f9",
							Namespace: "payments",
							Labels:    map[string]string{"app": "payments-api"},
						},
						Spec: corev1.PodSpec{
							NodeName: "worker-1",
							Containers: []corev1.Container{{
								Name:  "server",
								Image: "ghcr.io/opsllama/payments:v2",
								Ports: []corev1.ContainerPort{{ContainerPort: 8080}},
							}},
						},
						Status: corev1.PodStatus{
							Phase: corev1.PodRunning,
							Conditions: []corev1.PodCondition{{
								Type:    corev1.PodReady,
								Status:  corev1.ConditionFalse,
								Reason:  "ContainersNotReady",
								Message: "containers with unready status: [server]",
							}},
							ContainerStatuses: []corev1.ContainerStatus{{
								Name:  "server",
								Ready: false,
								State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
							}},
						},
					},
					warningEvent("payments", "Pod", "payments-api-6d8f9", "Unhealthy", "Readiness probe failed: HTTP probe failed with statuscode: 503"),
				}
			},
		},
		{
			name:          "node-pressure-evictions",
			namespace:     "prod",
			prompt:        "Investigate node MemoryPressure and pod evictions affecting batch-worker-1 in namespace prod.",
			expectedSkill: "node-pressure-evictions",
			objects: func() []runtime.Object {
				return []runtime.Object{
					&corev1.Node{
						ObjectMeta: metav1.ObjectMeta{Name: "worker-2"},
						Status: corev1.NodeStatus{
							Conditions: []corev1.NodeCondition{
								{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
								{
									Type:    corev1.NodeMemoryPressure,
									Status:  corev1.ConditionTrue,
									Reason:  "KubeletHasInsufficientMemory",
									Message: "kubelet has insufficient memory available",
								},
							},
						},
					},
					&corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{Name: "batch-worker-1", Namespace: "prod"},
						Spec:       corev1.PodSpec{NodeName: "worker-2", Containers: []corev1.Container{{Name: "batch", Image: "busybox"}}},
						Status: corev1.PodStatus{
							Phase:   corev1.PodFailed,
							Reason:  "Evicted",
							Message: "The node was low on resource: memory. Threshold quantity: 100Mi, available: 24Mi.",
						},
					},
					warningEvent("prod", "Pod", "batch-worker-1", "Evicted", "The node was low on resource: memory."),
					warningEvent("default", "Node", "worker-2", "NodeHasInsufficientMemory", "Node worker-2 status is now: NodeHasInsufficientMemory"),
				}
			},
		},
		{
			name:          "gpu-triage",
			namespace:     "sre-gpu",
			prompt:        "Investigate Pending GPU pod llm-infer-0 and GPU capacity in namespace sre-gpu.",
			expectedSkill: "gpu-triage",
			objects: func() []runtime.Object {
				gpuRes := corev1.ResourceName("nvidia.com/gpu")
				return []runtime.Object{
					&corev1.Node{
						ObjectMeta: metav1.ObjectMeta{
							Name:   "gpu-node-1",
							Labels: map[string]string{"nvidia.com/gpu.product": "NVIDIA-A100-SXM4-40GB"},
						},
						Status: corev1.NodeStatus{
							Capacity:    corev1.ResourceList{gpuRes: resource.MustParse("2")},
							Allocatable: corev1.ResourceList{gpuRes: resource.MustParse("2")},
							Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
						},
					},
					&corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{Name: "existing-gpu-job", Namespace: "sre-gpu"},
						Spec: corev1.PodSpec{
							NodeName: "gpu-node-1",
							Containers: []corev1.Container{{
								Name:  "train",
								Image: "nvidia/cuda:12.4.0-base",
								Resources: corev1.ResourceRequirements{
									Requests: corev1.ResourceList{gpuRes: resource.MustParse("2")},
									Limits:   corev1.ResourceList{gpuRes: resource.MustParse("2")},
								},
							}},
						},
						Status: corev1.PodStatus{Phase: corev1.PodRunning},
					},
					&corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{Name: "llm-infer-0", Namespace: "sre-gpu"},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{{
								Name:  "vllm",
								Image: "vllm/vllm-openai:latest",
								Resources: corev1.ResourceRequirements{
									Requests: corev1.ResourceList{gpuRes: resource.MustParse("1")},
									Limits:   corev1.ResourceList{gpuRes: resource.MustParse("1")},
								},
							}},
						},
						Status: corev1.PodStatus{
							Phase: corev1.PodPending,
							Conditions: []corev1.PodCondition{{
								Type:    corev1.PodScheduled,
								Status:  corev1.ConditionFalse,
								Reason:  "Unschedulable",
								Message: "0/1 nodes are available: 1 Insufficient nvidia.com/gpu.",
							}},
						},
					},
					warningEvent("sre-gpu", "Pod", "llm-infer-0", "FailedScheduling", "0/1 nodes are available: 1 Insufficient nvidia.com/gpu."),
				}
			},
		},
	}
}

func healthyNode(name string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status: corev1.NodeStatus{
			Capacity: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("4"),
				corev1.ResourceMemory: resource.MustParse("16Gi"),
			},
			Allocatable: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("4"),
				corev1.ResourceMemory: resource.MustParse("16Gi"),
			},
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
		},
	}
}

func warningEvent(ns, kind, objName, reason, msg string) *corev1.Event {
	return &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{
			Name:      objName + "-" + reason,
			Namespace: ns,
		},
		InvolvedObject: corev1.ObjectReference{
			Kind:      kind,
			Name:      objName,
			Namespace: ns,
		},
		Type:    corev1.EventTypeWarning,
		Reason:  reason,
		Message: msg,
	}
}
