---
name: crashloop-oom-triage
description: Triage CrashLoopBackOff pods, OOMKilled (exit 137) containers, probe restart loops, and container memory saturation
---
# Kubernetes CrashLoopBackOff & OOMKilled Triage Runbook

Follow this order when investigating crashing, restarting, or OOMKilled pods:

1. **Confirm affected pods & restart history**
   - Call `k8s_list_unhealthy_pods` and `k8s_list_restarted_pods` (scoped to `namespace`) to enumerate restarting workloads.
   - For each affected pod, call `k8s_get_pod` and `k8s_get_pod_restart_evidence` to inspect `exitCode`, termination `reason` (`OOMKilled` vs `Error`), container `resources.limits.memory`, and probe configuration.

2. **Distinguish OOMKilled, app crash, and probe kills**
   - Call `k8s_get_pod_logs` (`previous=true` when `restartCount > 0`) and `k8s_get_pod_events`:
     - Exit `137` with `OOMKilled` -> memory limit exceeded or memory leak.
     - Exit `1` / `2` -> application crash, bad env/secret/config, or panic in previous logs.
     - `Killing` / `Unhealthy` events -> liveness or startup probe timeout triggering restarts.

3. **Check live pod saturation & node pressure**
   - Call `k8s_top_pods` for current CPU/memory usage and `k8s_list_nodes` to rule out node-level `MemoryPressure` or evictions.

4. **Check historical Prometheus saturation (when `--enable-prometheus` is set)**
   - Compare working-set memory peaks against limits before recommending resize:
     - `max_over_time(container_memory_working_set_bytes{namespace="..."}[1h])`
     - `kube_pod_container_resource_limits{resource="memory",namespace="..."}`
   - Run queries with `prometheus_query` or `prometheus_query_range`.
