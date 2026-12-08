<!-- Generated from the opsllama.ai docs content. Edit the website data and regenerate. -->

# Permissions

The exact Kubernetes RBAC and AWS IAM permissions opsllama needs for read-only diagnosis, and the extra ones for recovery actions.

## Kubernetes: read-only (required)

Bind this ClusterRole to the identity opsllama runs as. It covers every always-on Kubernetes tool. The Helm chart creates it for you.

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: opsllama-readonly
rules:
  - apiGroups: [""]
    resources: ["pods", "pods/log", "nodes", "events", "services", "endpoints",
                "resourcequotas", "persistentvolumeclaims", "namespaces"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["apps"]
    resources: ["deployments", "daemonsets", "statefulsets", "replicasets",
                "controllerrevisions"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["metrics.k8s.io"]
    resources: ["pods", "nodes"]
    verbs: ["get", "list"]
  - apiGroups: ["discovery.k8s.io"]
    resources: ["endpointslices"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["events.k8s.io"]
    resources: ["events"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["apiextensions.k8s.io"]
    resources: ["customresourcedefinitions"]
    verbs: ["get", "list"]
```

## Kubernetes: optional read access

Helm release tools read release Secrets, so they need `get` and `list` on Secrets. That is off by default in the chart (`rbac.diagnostic.helm`) because it is a broad grant. Argo CD, Flux, KEDA and Karpenter tools need read access to their custom resources (`rbac.diagnostic.argocd`, `flux`, `keda`, `karpenter`).

## Kubernetes: recovery (optional)

Grant this Role only in the namespaces where you allow writes. It adds `patch` on workloads, plus `list` on ReplicaSets and ControllerRevisions for rollout undo. The identity still needs the read-only ClusterRole for `get`.

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: opsllama-recovery
  namespace: payments
rules:
  - apiGroups: ["apps"]
    resources: ["deployments", "daemonsets", "statefulsets"]
    verbs: ["patch"]
  - apiGroups: ["apps"]
    resources: ["replicasets", "controllerrevisions"]
    verbs: ["list"]
```

## AWS IAM

EKS discovery needs read access to the cluster plus a Kubernetes identity (an EKS access entry with `AmazonEKSViewPolicy` works). Each AWS service flag needs read-only permissions for that service; the AWS managed read-only policies cover them, or you can write a narrower policy. For example, `--enable-cloudwatch` uses:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Resource": "*", "Action": [
        "cloudwatch:GetMetricData", "cloudwatch:DescribeAlarms",
        "logs:StartQuery", "logs:GetQueryResults", "logs:StopQuery",
        "elasticloadbalancing:DescribeTargetHealth",
        "elasticloadbalancing:DescribeTargetGroups",
        "elasticloadbalancing:DescribeLoadBalancers",
        "dynamodb:DescribeTable", "dynamodb:DescribeTimeToLive" ] }
  ]
}
```

## GKE, AKS and exec-based kubeconfigs

For security, opsllama rejects kubeconfig `exec` plugins (such as `gke-gcloud-auth-plugin`) and legacy `auth-provider` blocks, so it never runs an external program to get credentials. On GKE, AKS and similar platforms, run opsllama in the cluster (ServiceAccount auth is detected automatically) or use a kubeconfig with a short-lived bearer token or client certificate.
