# opsllama Helm chart

Installs the [opsllama](https://github.com/devops-thiago/opsllama) autonomous SRE
diagnostic agent into a Kubernetes cluster so it can assess the cluster via its
in-cluster `ServiceAccount` with minimal operator intervention.

The chart provisions:

- A **ServiceAccount** with a configurable workload identity:
  **IRSA**, **EKS Pod Identity**, **static credentials via Secret**, or **none**.
- A read-only **diagnostic `ClusterRole`** covering core diagnostic tools (pods,
  events, logs, workloads, services, EndpointSlices, PVCs, ResourceQuotas, metrics)
  plus opt-in grants for **Helm Secrets**, **Argo CD**, **Flux**, **KEDA**, and **Karpenter**.
- Optional namespace-scoped **recovery `Role`s** granting `patch` on
  Deployments/DaemonSets/StatefulSets (rollout-restart, plus optional `list` on
  ReplicaSets/ControllerRevisions for rollout-undo), restricted to an explicit allow-list.
- An optional **diagnostic `CronJob`** (`cronjob.enabled=true`) for scheduled or
  on-demand (`kubectl create job --from=cronjob/...`) in-cluster diagnostics.
- An optional **`opsllama-controller` Deployment** (`controller.enabled=true`,
  requires explicit `controller.command` or `controller.args`; the Diagnosis-CR
  watch loop lands in #58/#59).
- An optional **bundled Ollama Deployment** (`ollama.mode=bundled`, with GPU
  defaults toggleable via `ollama.bundled.gpu.enabled=false` for CPU/kind tests).
- Optional **`AGENTS.md` instructions**, **`SKILL.md` runbook skills**, **MCP server
  config (`mcp.json`)**, and **OTLP telemetry** configuration.

## Quick start

```bash
# From the GHCR OCI registry:
helm install opsllama oci://ghcr.io/devops-thiago/charts/opsllama \
  --namespace opsllama --create-namespace

# Or from a local checkout:
helm install opsllama ./charts/opsllama --namespace opsllama --create-namespace
```

A default install provisions **RBAC + ServiceAccount only** (`controller.enabled=false`,
`cronjob.enabled=false`) so no idle Deployment enters `CrashLoopBackOff`, and grants
**diagnostic (read-only) permissions only**. Recovery requires an explicit opt-in
(`rbac.recovery.enabled=true` plus a namespace allow-list).

## Examples

### Scheduled or on-demand CronJob diagnostics + bundled CPU Ollama

```yaml
model: qwen4:35b-a3b-q4_K_M

cronjob:
  enabled: true
  schedule: "*/30 * * * *"
  task: "Inspect all unhealthy pods and recent Warning events"
  args: ["--json", "--log-level", "info"]

ollama:
  mode: bundled
  bundled:
    gpu:
      enabled: false # omit GPU nodeSelector and nvidia.com/gpu limit on CPU/kind clusters
```

Then run a check immediately without waiting for the cron schedule:

```bash
kubectl -n opsllama create job --from=cronjob/opsllama-check manual-check-1
kubectl -n opsllama logs job/manual-check-1 -f
```

### EKS with IRSA + external Ollama + Skills + MCP

```yaml
serviceAccount:
  identity: irsa
  roleArn: arn:aws:iam::111122223333:role/opsllama

ollama:
  mode: external
  url: http://ollama.ml.svc.cluster.local:11434

cronjob:
  enabled: true

skills:
  inline:
    service-triage: |
      ---
      name: service-triage
      description: Standard outage triage checklist
      ---
      Check endpoints and recent rollouts first.

mcp:
  enabled: true
  secretName: opsllama-mcp-config # Secret with key `mcp.json`

rbac:
  diagnostic:
    helm: true
    argocd: true
```

### EKS Pod Identity

```yaml
serviceAccount:
  identity: podIdentity
```

Then create the association out of band (substitute `<sa-name>` with the rendered
ServiceAccount name — derive it with
`helm template <release-name> ./charts/opsllama | grep 'name:'`):

```bash
aws eks create-pod-identity-association \
  --cluster-name my-cluster --namespace <namespace> \
  --service-account <sa-name> --role-arn arn:aws:iam::111122223333:role/opsllama
```

### Non-EKS with static credentials

```bash
kubectl create secret generic opsllama-aws \
  --from-literal=AWS_ACCESS_KEY_ID=AKIA... \
  --from-literal=AWS_SECRET_ACCESS_KEY=... \
  --from-literal=AWS_REGION=us-east-1
```

```yaml
serviceAccount:
  identity: secret
  awsCredentialsSecret: opsllama-aws
```

### Enable recovery in specific namespaces

```yaml
rbac:
  recovery:
    enabled: true
    namespaces: ["payments", "checkout"]
```

This grants `patch` on workloads (rollout-restart) **only** in `payments` and
`checkout`. Namespaces listed in `rbac.excludeNamespaces`, any `kube-*`
namespace, and the release namespace are rejected. To also allow rollout-undo
(adds `list` on ReplicaSets/ControllerRevisions), set
`rbac.recovery.allowRolloutUndo=true`.

### Bundled Ollama on GPU nodes

```yaml
ollama:
  mode: bundled
  bundled:
    image: ollama/ollama:0.40.21
    gpu:
      enabled: true
    tolerations:
      - key: nvidia.com/gpu
        operator: Exists
        effect: NoSchedule
    persistence:
      enabled: true
      size: 50Gi
```

When `ollama.mode=bundled`, the container's `OPSLLAMA_OLLAMA_HOST` is wired to
the in-cluster bundled Service automatically, and `HOME=/tmp` is configured so
Ollama runs cleanly under non-root `uid 65532`.

### Provide AGENTS.md

Reference an existing ConfigMap (must contain an `AGENTS.md` key):

```yaml
agentsConfigMap: my-agents
```

…or let the chart create one from inline content:

```yaml
agentsContent: |
  # Agent instructions
  Prefer the least disruptive remediation.
```

The file is mounted at `/etc/opsllama/AGENTS.md` and exposed via
`OPSLLAMA_INSTRUCTIONS`.

## Values

| Key | Default | Description |
| --- | --- | --- |
| `nameOverride` | `""` | Override the chart name used in resource names. |
| `fullnameOverride` | `""` | Override the fully qualified release name. |
| `image.repository` | `ghcr.io/devops-thiago/opsllama` | Container image repository. |
| `image.pullPolicy` | `IfNotPresent` | Container image pull policy. |
| `image.tag` | `""` | Image tag (defaults to the chart `appVersion`). |
| `imagePullSecrets` | `[]` | Existing pull secrets for private registries. |
| `model` | `""` | Default Ollama model (`OPSLLAMA_MODEL`). |
| `controller.enabled` | `false` | Deploy the controller Deployment (requires `command` or `args`). |
| `controller.replicas` | `1` | Number of controller replicas. |
| `controller.command` | `[]` | Entrypoint override (empty = image default). |
| `controller.args` | `[]` | Arguments for the controller container. |
| `controller.extraEnv` | `[]` | Extra raw `env` entries. |
| `controller.extraEnvFrom` | `[]` | Extra `envFrom` sources (ConfigMap/Secret refs). |
| `controller.resources` | requests 100m/128Mi/100Mi, limits 500m/512Mi/500Mi | Container compute resources. |
| `controller.nodeSelector` | `{}` | Pod node selector. |
| `controller.tolerations` | `[]` | Pod tolerations. |
| `controller.affinity` | `{}` | Pod affinity rules. |
| `controller.podAnnotations` | `{}` | Pod annotations. |
| `controller.podLabels` | `{}` | Pod labels. |
| `controller.podSecurityContext` | runAsNonRoot, uid 65532, RuntimeDefault | Pod security context. |
| `controller.securityContext` | no-priv-esc, read-only rootfs, drop ALL | Container security context. |
| `cronjob.enabled` | `false` | Deploy a scheduled diagnostic `CronJob`. |
| `cronjob.schedule` | `"0 * * * *"` | Cron schedule expression. |
| `cronjob.task` | `"Check cluster health and report any unhealthy workloads"` | Positional task prompt passed to `opsllama`. |
| `cronjob.args` | `[]` | Extra CLI arguments appended after `cronjob.task`. |
| `cronjob.concurrencyPolicy` | `Forbid` | CronJob concurrency policy. |
| `cronjob.successfulJobsHistoryLimit` | `3` | Successful Job history limit. |
| `cronjob.failedJobsHistoryLimit` | `3` | Failed Job history limit. |
| `cronjob.backoffLimit` | `0` | Job backoff limit. |
| `cronjob.activeDeadlineSeconds` | `900` | Max Job runtime in seconds. |
| `serviceAccount.create` | `true` | Create the ServiceAccount. |
| `serviceAccount.name` | `""` | ServiceAccount name (required when `create=false`). |
| `serviceAccount.identity` | `none` | `irsa` \| `podIdentity` \| `secret` \| `none`. |
| `serviceAccount.roleArn` | `""` | IAM role ARN for IRSA (`identity=irsa` and `create=true`). |
| `serviceAccount.awsCredentialsSecret` | `""` | Existing AWS creds Secret (`identity=secret`). |
| `serviceAccount.annotations` | `{}` | Extra ServiceAccount annotations. |
| `rbac.create` | `true` | Create RBAC resources. |
| `rbac.diagnostic.enabled` | `true` | Create the read-only diagnostic ClusterRole + binding. |
| `rbac.diagnostic.helm` | `false` | Grant `get`/`list` on Secrets for `helm_*` tools. |
| `rbac.diagnostic.argocd` | `false` | Grant `get`/`list` on Argo CD `applications`. |
| `rbac.diagnostic.flux` | `false` | Grant `get`/`list` on Flux `kustomizations` and `helmreleases`. |
| `rbac.diagnostic.keda` | `false` | Grant `get`/`list` on KEDA `scaledobjects` and `scaledjobs`. |
| `rbac.diagnostic.karpenter` | `false` | Grant `get`/`list` on Karpenter `nodepools` and `nodeclaims`. |
| `rbac.recovery.enabled` | `false` | Create namespace-scoped recovery Roles. |
| `rbac.recovery.namespaces` | `[]` | Allow-list of namespaces for recovery grants. |
| `rbac.recovery.allowRolloutUndo` | `false` | Also grant `list` on ReplicaSets/ControllerRevisions. |
| `rbac.excludeNamespaces` | `[kube-system, kube-public, kube-node-lease]` | Namespaces rejected from recovery grants. |
| `ollama.mode` | `external` | `external` \| `bundled`. |
| `ollama.url` | `http://ollama:11434` | External Ollama URL (required when `mode=external`). |
| `ollama.bundled.image` | `ollama/ollama:0.40.21` | Bundled Ollama image. |
| `ollama.bundled.pullPolicy` | `IfNotPresent` | Bundled Ollama pull policy. |
| `ollama.bundled.port` | `11434` | Bundled Ollama service port. |
| `ollama.bundled.gpu.enabled` | `true` | Apply default NVIDIA GPU nodeSelector and resource limit when overrides are empty. |
| `ollama.bundled.nodeSelector` | `{}` | Custom node selector overrides. |
| `ollama.bundled.tolerations` | `[]` | Bundled Ollama tolerations. |
| `ollama.bundled.resources` | `{}` | Custom compute resource overrides. |
| `ollama.bundled.readinessProbe` | `httpGet /api/tags` | Readiness probe for bundled Ollama. |
| `ollama.bundled.livenessProbe` | `httpGet /api/tags` | Liveness probe for bundled Ollama. |
| `ollama.bundled.modelsPath` | `/models` | Model store directory (`OLLAMA_MODELS`). |
| `ollama.bundled.podSecurityContext` | non-root `65532`, `fsGroup: 65532`, `RuntimeDefault` | Pod security context for bundled Ollama. |
| `ollama.bundled.securityContext` | drops `ALL` caps, no privilege escalation | Container security context for bundled Ollama. |
| `ollama.bundled.persistence.enabled` | `false` | Persist models in a PVC (`emptyDir` when off). |
| `ollama.bundled.persistence.size` | `50Gi` | PVC size when persistence is enabled. |
| `ollama.bundled.persistence.storageClass` | `""` | PVC storage class. |
| `agentsConfigMap` | `""` | Existing ConfigMap with an `AGENTS.md` key. |
| `agentsContent` | `""` | Inline `AGENTS.md` content. |
| `skills.configMap` | `""` | Existing ConfigMap with skill runbook entries. |
| `skills.configMapKeys` | `[]` | Keys in `skills.configMap` mapped to `<key>/SKILL.md`. |
| `skills.inline` | `{}` | Inline map of `<skill-name>: "<SKILL.md content>"`. |
| `mcp.enabled` | `false` | Enable MCP servers (`OPSLLAMA_ENABLE_MCP=true`). |
| `mcp.allowMutating` | `false` | Allow mutating MCP tools (`OPSLLAMA_MCP_ALLOW_MUTATING=true`). |
| `mcp.secretName` | `""` | Existing Secret containing `mcp.json`. |
| `mcp.configMap` | `""` | Existing ConfigMap containing `mcp.json`. |
| `mcp.config` | `""` | Inline `mcp.json` content (avoid secrets in values). |
| `otel.endpoint` | `""` | OTLP collector endpoint (`OPSLLAMA_OTEL_ENDPOINT`). |
| `otel.insecure` | `false` | Disable OTLP TLS (`OPSLLAMA_OTEL_INSECURE=true`). |
| `otel.protocol` | `""` | OTLP protocol (`grpc` \| `http/protobuf`). |

## Validation

```bash
helm lint charts/opsllama
helm template opsllama charts/opsllama | kubeconform -strict -summary
```

The chart fails fast (via `helm template`/`helm install`) when:

- `serviceAccount.identity` is not one of the four supported values,
- `identity=irsa` without `roleArn` when `serviceAccount.create=true`,
- `identity=secret` without `awsCredentialsSecret`,
- a `rbac.recovery.namespaces` entry is also in `rbac.excludeNamespaces`,
- `ollama.mode` is neither `external` nor `bundled`,
- `controller.enabled=true` without `controller.command` or `controller.args`,
- `cronjob.enabled=true` without `cronjob.task` or `cronjob.args`,
- `mcp.enabled=true` without `mcp.secretName`, `mcp.configMap`, or `mcp.config`.
