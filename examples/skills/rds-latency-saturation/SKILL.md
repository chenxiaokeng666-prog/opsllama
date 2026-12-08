---
name: rds-latency-saturation
description: Triage AWS RDS and Aurora latency spikes, connection exhaustion, I/O bottlenecks, wait events, and slow SQL queries
---
# AWS RDS & Aurora Latency / Saturation Triage Runbook

Follow this order when investigating database latency spikes, connection exhaustion, or IOPS saturation on RDS/Aurora:

1. **Inspect DB topology, status & recent events**
   - Call `rds_describe_instance` and/or `rds_describe_cluster` to confirm engine version, instance class, storage type, and Multi-AZ / reader role state.
   - Call `rds_describe_events` and `rds_describe_pending_maintenance` to catch recent failovers, storage scaling, or maintenance restarts.

2. **Correlate CPU, connection, memory & I/O saturation**
   - Check `rds_get_connections_metric`, `rds_get_io_metrics` (`ReadLatency`/`WriteLatency`/IOPS/QueueDepth), `rds_get_capacity_metrics` (FreeableMemory/CPU/Disk), and `rds_enhanced_os_metrics`.

3. **Isolate top wait events & offending SQL**
   - Call `rds_pi_db_load` and `rds_pi_top_sql` to identify dominant wait events (e.g., `IO:DataFileRead`, `Lock:transactionid`, `CPU`) and top SQL digests.
   - Retrieve full SQL text via `rds_pi_sql_text` and inspect slow query patterns via `rds_query_slow_log`.
