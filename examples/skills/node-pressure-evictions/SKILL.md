---
name: node-pressure-evictions
description: Triage NotReady nodes, MemoryPressure, DiskPressure, PIDPressure, pod evictions, and historical node pressure spikes
---
# Node Pressure & Pod Eviction Triage Runbook

Follow this order when investigating node instability, pressure conditions, or evicted pods:

1. **Inspect node conditions & taints**
   - Call `k8s_list_nodes` across the cluster, then call `k8s_describe_node` and `k8s_get_node_events` on affected or tainted nodes.
   - Note: positive CSI driver conditions ending in `*/Ready=True` (e.g., `pd.csi.storage.gke.io/Ready=True`) are healthy signals; distinguish them from true `NotReady`, `MemoryPressure=True`, `DiskPressure=True`, or `PIDPressure=True` conditions.

2. **Correlate pod evictions & live utilization**
   - Call `k8s_list_warning_events` and `k8s_list_unhealthy_pods` to locate `Evicted` pods, preemption events, or `NodeAffinity` / `DiskPressure` failures.
   - Capture live resource saturation with `k8s_top_nodes` and `k8s_top_pods`.

3. **Always verify historical pressure (when Prometheus or MCP observability is enabled)**
   - Live node conditions often return to `False` after evictions relieve pressure. For past or intermittent spikes, ALWAYS run historical queries before concluding a node is healthy:
     - Use `prometheus_query_range` with range expressions such as `max_over_time(...[6h])`.
     - If Grafana/Loki `mcp_*` tools are available, run bounded `range` LogQL queries filtered on `Evicted|MemoryPressure|DiskPressure|OOMKilled`.
