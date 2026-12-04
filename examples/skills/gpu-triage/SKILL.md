---
name: gpu-triage
description: Triage Kubernetes GPU node capacity, Pending GPU pods, CUDA OOM crashes, and NVIDIA DCGM metrics
---
# Kubernetes GPU Triage Runbook

Follow this order when investigating GPU workload or node incidents:

1. **Cluster GPU inventory & pod status**
   - Call `k8s_gpu_overview` (optionally scoped to `namespace`) to inspect:
     - GPU node `capacity`, `allocatable`, `requested`, `available`, `gpu_labels` (product/driver/CUDA/MIG), and `taints`.
     - `pending_gpu_pods` (check `unschedulable_reason`, `node_selector`, `runtime_class_name`, `tolerations`).
     - `unhealthy_gpu_pods` (`CrashLoopBackOff`, `OOMKilled`, non-zero exit codes).
     - `gpu_daemonsets` (`nvidia-device-plugin`, `gpu-operator`, `dcgm-exporter`, `gpu-feature-discovery`).

2. **Deep-dive failing or Pending pods & nodes**
   - For any Pending or crashing GPU pod, call `k8s_get_pod`, `k8s_get_pod_events`, and `k8s_get_pod_logs` (`previous=true` if restarting) to catch `CUDA out of memory`, `RuntimeClass` errors, or missing tolerations.
   - For degraded GPU nodes or Autoscaler bottlenecks, call `k8s_describe_node` and `k8s_get_node_events` (look for NVRM / `Xid` errors or `NvidiaSMI` issues).

3. **NVIDIA DCGM Prometheus checks (when `--enable-prometheus` is set)**
   - Xid hardware/driver errors (any value > 0 warrants node cordon/drain check):
     `DCGM_FI_DEV_XID_ERRORS > 0`
   - GPU framebuffer memory pressure (VRAM saturation / OOM risk):
     `DCGM_FI_DEV_FB_USED / (DCGM_FI_DEV_FB_USED + DCGM_FI_DEV_FB_FREE)`
   - GPU compute utilization & thermal/power throttling:
     `DCGM_FI_DEV_GPU_UTIL`, `DCGM_FI_DEV_GPU_TEMP`, `DCGM_FI_DEV_POWER_USAGE`
