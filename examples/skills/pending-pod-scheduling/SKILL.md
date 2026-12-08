---
name: pending-pod-scheduling
description: Triage Pending Kubernetes pods blocked by scheduling constraints, ResourceQuotas, Pending PVCs, taints, or autoscaler capacity
---
# Pending Pod & Scheduling Triage Runbook

Follow this order when pods are stuck in `Pending` or fail to schedule:

1. **Inspect pod spec & scheduler events**
   - Call `k8s_list_unhealthy_pods` to find `Pending` pods, then call `k8s_get_pod` and `k8s_get_pod_events` for each stuck pod.
   - Identify exact scheduler failure reasons (`FailedScheduling`, `Insufficient cpu/memory`, `untolerated taint`, `node(s) didn't match Pod's node affinity/selector`, or unbound PVC errors).

2. **Check ResourceQuotas & PersistentVolumeClaims**
   - Call `k8s_get_resource_quotas` (scoped to `namespace`) to verify whether pod counts or CPU/memory hard limits are exhausted.
   - Call `k8s_list_pending_pvcs` to catch `WaitingForFirstConsumer` or missing `StorageClass` / CSI provisioning failures.

3. **Check node capacity & taints**
   - Call `k8s_list_nodes` and `k8s_describe_node` to compare allocatable capacity, active taints, and node labels against the Pending pod's requests and tolerations.

4. **Check autoscalers (when Karpenter or KEDA is enabled)**
   - Call `karpenter_list_nodepools` and `karpenter_list_nodeclaims` for stalled node provisioning, or `keda_list_scaledobjects` / `keda_list_scaledjobs` for stalled scaling triggers.
