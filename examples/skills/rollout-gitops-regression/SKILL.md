---
name: rollout-gitops-regression
description: Triage failed Kubernetes rollouts, Helm release regressions, and Argo CD or Flux GitOps sync drift
---
# Rollout, Helm & GitOps Regression Triage Runbook

Follow this order when a recent deployment, Helm upgrade, or GitOps sync causes degraded workloads:

1. **Inspect degraded workloads & new-revision pods**
   - Call `k8s_list_failing_workloads` and `k8s_get_workload_status` to check stalled rollouts, `ProgressDeadlineExceeded`, or unavailable replicas.
   - Inspect failing new-ReplicaSet pods using `k8s_get_pod`, `k8s_get_pod_events`, and `k8s_get_pod_logs`.

2. **Inspect Helm release state & revision diff**
   - Call `helm_list_releases`, `helm_release_history`, and `helm_get_values` to identify recent upgrades, `failed` / `pending-upgrade` states, or broken chart value overrides relative to the last healthy revision.

3. **Check Argo CD & Flux sync drift (when enabled)**
   - Call `argo_list_apps` and `argo_get_app` for OutOfSync/Degraded resources, or `flux_list_kustomizations` and `flux_list_helmreleases` for stalled reconciliations.

4. **Guardrail Reminder**
   - Remain strictly read-only unless recovery flags (`--enable-helm-rollback`, `--enable-rollout-undo`, or `--enable-rollout-restart`) AND `--write-namespaces` are explicitly enabled for the target namespace.
