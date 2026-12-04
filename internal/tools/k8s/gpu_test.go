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

package k8s_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/devops-thiago/opsllama/internal/tools"
	k8stools "github.com/devops-thiago/opsllama/internal/tools/k8s"
)

func TestGPUOverview_EmptyCluster(t *testing.T) {
	cpuNode := makeReadyNode("cpu-1")
	kube := fake.NewSimpleClientset(cpuNode)

	tool := k8stools.GPUOverviewTool{}
	require.Equal(t, tools.OutputHintCategoryTruncated, tool.MaxOutputHint())

	args, failEnv := tool.Validate([]byte(`{}`))
	require.Nil(t, failEnv)

	env, err := tool.Execute(context.Background(), args, makeDeps(kube))
	require.NoError(t, err)
	require.Equal(t, tools.OutcomeOK, env.Outcome)
	require.Contains(t, env.Summary, "no GPU nodes")
}

func TestGPUOverview_NodesPodsAndDaemonSets(t *testing.T) {
	gpuNode := makeReadyNode("gpu-node-a100")
	gpuNode.Labels = map[string]string{
		"nvidia.com/gpu.product":       "NVIDIA-A100-SXM4-80GB",
		"nvidia.com/cuda.driver.major": "550",
		"kubernetes.io/hostname":       "gpu-node-a100",
		"nvidia.com/leak-test":         "token=abcsecret123",
	}
	gpuNode.Status.Capacity[corev1.ResourceName("nvidia.com/gpu")] = resource.MustParse("4")
	gpuNode.Status.Allocatable[corev1.ResourceName("nvidia.com/gpu")] = resource.MustParse("4")
	gpuNode.Spec.Taints = []corev1.Taint{{Key: "nvidia.com/gpu", Value: "present", Effect: corev1.TaintEffectNoSchedule}}

	migNode := makeReadyNode("gpu-node-mig")
	migNode.Labels = map[string]string{"nvidia.com/mig.strategy": "mixed"}
	migNode.Status.Capacity[corev1.ResourceName("nvidia.com/mig-1g.5gb")] = resource.MustParse("7")
	migNode.Status.Allocatable[corev1.ResourceName("nvidia.com/mig-1g.5gb")] = resource.MustParse("7")

	cpuNode := makeReadyNode("cpu-only")

	runningPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml-prod", Name: "vllm-server"},
		Spec: corev1.PodSpec{
			NodeName: "gpu-node-a100",
			Containers: []corev1.Container{{
				Name: "vllm",
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceName("nvidia.com/gpu"): resource.MustParse("2")},
					Limits:   corev1.ResourceList{corev1.ResourceName("nvidia.com/gpu"): resource.MustParse("2")},
				},
			}},
		},
		Status: corev1.PodStatus{
			Phase:             corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{Name: "vllm", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}},
		},
	}

	// Completed pod on the same node must not count against available GPUs.
	completedPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml-prod", Name: "completed-eval"},
		Spec: corev1.PodSpec{
			NodeName: "gpu-node-a100",
			Containers: []corev1.Container{{
				Name: "eval",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceName("nvidia.com/gpu"): resource.MustParse("4")},
				},
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodSucceeded},
	}

	rc := "nvidia"
	pendingPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml-dev", Name: "train-h100"},
		Spec: corev1.PodSpec{
			RuntimeClassName: &rc,
			NodeSelector:     map[string]string{"nvidia.com/gpu.product": "NVIDIA-H100-80GB-HBM3"},
			Containers: []corev1.Container{{
				Name: "trainer",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceName("nvidia.com/gpu"): resource.MustParse("4")},
				},
			}},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			Conditions: []corev1.PodCondition{{
				Type:    corev1.PodScheduled,
				Status:  corev1.ConditionFalse,
				Reason:  "Unschedulable",
				Message: "0/3 nodes are available: 1 Insufficient nvidia.com/gpu, 2 node(s) didn't match Pod's node affinity/selector.",
			}},
		},
	}

	oomPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml-dev", Name: "cuda-oom-pod"},
		Spec: corev1.PodSpec{
			NodeName: "gpu-node-a100",
			Containers: []corev1.Container{{
				Name: "worker",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceName("nvidia.com/gpu"): resource.MustParse("1")},
				},
			}},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "worker",
				RestartCount: 3,
				State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
				LastTerminationState: corev1.ContainerState{
					Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 137},
				},
			}},
		},
	}

	gpuDS := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "gpu-operator", Name: "nvidia-device-plugin-daemonset"},
		Status: appsv1.DaemonSetStatus{
			DesiredNumberScheduled: 2,
			NumberReady:            1,
			NumberUnavailable:      1,
		},
	}
	unrelatedDS := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: "kube-proxy"},
		Status:     appsv1.DaemonSetStatus{DesiredNumberScheduled: 3, NumberReady: 3},
	}

	kube := fake.NewSimpleClientset(gpuNode, migNode, cpuNode, runningPod, completedPod, pendingPod, oomPod, gpuDS, unrelatedDS)

	tool := k8stools.GPUOverviewTool{}
	args, failEnv := tool.Validate([]byte(`{}`))
	require.Nil(t, failEnv)

	env, err := tool.Execute(context.Background(), args, makeDeps(kube))
	require.NoError(t, err)
	require.Equal(t, tools.OutcomeOK, env.Outcome)
	require.Contains(t, env.Summary, "2 GPU node(s)")
	require.Contains(t, env.Summary, "1 running GPU pod(s)")
	require.Contains(t, env.Summary, "1 pending GPU pod(s)")
	require.Contains(t, env.Summary, "1 unhealthy GPU pod(s)")
	require.Contains(t, env.Summary, "1 GPU DaemonSet(s)")

	var out struct {
		GPUNodes []struct {
			Name        string            `json:"name"`
			Capacity    map[string]int64  `json:"capacity"`
			Allocatable map[string]int64  `json:"allocatable"`
			Requested   map[string]int64  `json:"requested"`
			Available   map[string]int64  `json:"available"`
			GPULabels   map[string]string `json:"gpu_labels"`
		} `json:"gpu_nodes"`
		PendingGPUPods []struct {
			Name             string `json:"name"`
			RuntimeClassName string `json:"runtime_class_name"`
			UnschedulableMsg string `json:"unschedulable_reason"`
		} `json:"pending_gpu_pods"`
		UnhealthyGPUPods []struct {
			Name     string `json:"name"`
			Reason   string `json:"reason"`
			ExitCode *int32 `json:"exit_code"`
		} `json:"unhealthy_gpu_pods"`
		GPUDaemonSets []struct {
			Name        string `json:"name"`
			Desired     int32  `json:"desired"`
			Ready       int32  `json:"ready"`
			Unavailable int32  `json:"unavailable"`
		} `json:"gpu_daemonsets"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &out))
	require.Len(t, out.GPUNodes, 2)

	// gpu-node-a100: 4 allocatable, 2 (runningPod) + 1 (oomPod) = 3 requested, 1 available.
	require.Equal(t, "gpu-node-a100", out.GPUNodes[0].Name)
	require.Equal(t, int64(4), out.GPUNodes[0].Capacity["nvidia.com/gpu"])
	require.Equal(t, int64(3), out.GPUNodes[0].Requested["nvidia.com/gpu"])
	require.Equal(t, int64(1), out.GPUNodes[0].Available["nvidia.com/gpu"])
	require.Equal(t, "NVIDIA-A100-SXM4-80GB", out.GPUNodes[0].GPULabels["nvidia.com/gpu.product"])
	require.NotContains(t, out.GPUNodes[0].GPULabels["nvidia.com/leak-test"], "abcsecret123")
	require.NotContains(t, out.GPUNodes[0].GPULabels, "kubernetes.io/hostname")

	require.Len(t, out.PendingGPUPods, 1)
	require.Equal(t, "train-h100", out.PendingGPUPods[0].Name)
	require.Equal(t, "nvidia", out.PendingGPUPods[0].RuntimeClassName)
	require.Contains(t, out.PendingGPUPods[0].UnschedulableMsg, "Insufficient nvidia.com/gpu")

	require.Len(t, out.UnhealthyGPUPods, 1)
	require.Equal(t, "cuda-oom-pod", out.UnhealthyGPUPods[0].Name)
	require.Equal(t, "CrashLoopBackOff", out.UnhealthyGPUPods[0].Reason)
	require.NotNil(t, out.UnhealthyGPUPods[0].ExitCode)
	require.Equal(t, int32(137), *out.UnhealthyGPUPods[0].ExitCode)

	require.Len(t, out.GPUDaemonSets, 1)
	require.Equal(t, "nvidia-device-plugin-daemonset", out.GPUDaemonSets[0].Name)
	require.Equal(t, int32(1), out.GPUDaemonSets[0].Unavailable)

	// Namespace filter restricts reported pending/unhealthy pods while keeping cluster node allocation accurate.
	nsArgs, failEnv := tool.Validate([]byte(`{"namespace":"ml-prod"}`))
	require.Nil(t, failEnv)
	nsEnv, err := tool.Execute(context.Background(), nsArgs, makeDeps(kube))
	require.NoError(t, err)
	require.Contains(t, nsEnv.Summary, "2 GPU node(s), 1 running GPU pod(s), 0 pending GPU pod(s), 0 unhealthy GPU pod(s)")
}

func TestGPUOverview_Validate(t *testing.T) {
	tool := k8stools.GPUOverviewTool{}
	_, failEnv := tool.Validate([]byte(`{"namespace":"INVALID_NS"}`))
	require.NotNil(t, failEnv)
	require.Equal(t, tools.OutcomeInvalidArgs, failEnv.Outcome)
}
