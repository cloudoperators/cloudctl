# hack/

Utility scripts for kubeconfig comparison and analysis.

## Background: Two Kubeconfig Providers

There are two independent systems that produce kubeconfigs for the same set of clusters. Understanding their architecture is essential before interpreting any comparison output.

### Provider 1 — kubeconfig-generator → kubectl-registry (current: u8s)

```
kubeconfig-generator (separate repo)
  ├── reads Cluster + Secret resources from the Greenhouse management cluster
  ├── assembles a kubeconfig per cluster (server URL, CA, OIDC config)
  └── uploads each kubeconfig as a file to a Swift object storage bucket

kubectl-registry
  ├── reads those Swift bucket files
  └── exposes a single merged JSON API: GET /api/latest
```

`u8s` (the current CLI tool used by the team) consumes data from `kubectl-registry`.

The OIDC `client-id` and `client-secret` in the registry come from whatever Secret the
kubeconfig-generator was configured to use for that organization (e.g. `sci-oidc` in the
`sci` namespace). The CA comes from the cluster's Secret as injected by `secrets-injector`
using the `cloud.sap/injected-refs` annotation — which in turn is populated from the
`caCrt` field in the Helm values file for that cluster.

**Known gap**: kubeconfig-generator only watches `Cluster` objects, not Secrets. If
Gardener rotates a cluster's CA, the Secret is updated by secrets-injector but the
Cluster object is unchanged, so kubeconfig-generator does not reconcile until its
10-hour periodic resync. The `caCrt` in the Helm values file must also be updated
manually (via PR) to keep secrets-injector injecting the correct value.

### Provider 2 — ClusterKubeconfig controller → ClusterKubeconfig CRDs (future: cloudctl)

```
ClusterKubeconfig controller (part of Greenhouse)
  ├── watches Cluster, Secret, Organization, and Organization Secrets
  ├── assembles kubeconfig data per cluster
  └── writes ClusterKubeconfig custom resources in the management cluster
```

`cloudctl sync` reads `ClusterKubeconfig` resources directly from the Greenhouse
management cluster.

The OIDC `client-id` and `client-secret` in the CRD come from the `Organization`
object's `spec.authentication.oidc.clientIDReference` / `clientSecretReference` (pointing
to a Secret in the org namespace), or from a per-cluster `greenhouse.sap/oidc-override`
annotation on the cluster's Secret.

The CA comes from the cluster's Secret (same `secrets-injector` path), but because the
controller watches Secrets directly, CA rotations are picked up automatically without
manual intervention.

### Migration path

The team is migrating from `u8s` (registry-based) to `cloudctl` (CRD-based). During the
transition, both providers must serve equivalent data for the same clusters. Divergence
causes users on one tool to get different — potentially broken — kubeconfigs.

### Why differences occur

| Difference type | Likely cause |
|-----------------|--------------|
| CA mismatch (registry stale) | Gardener rotated CA; kubeconfig-generator not yet reconciled (10h window) or `caCrt` in values.yaml not updated |
| CA mismatch (CRD stale) | `caCrt` in values.yaml updated but secrets-injector not yet rolled out |
| OIDC client-id/secret mismatch | Different OIDC Secrets configured for the two generators; or one side has rotated credentials that the other has not picked up |
| Cluster only in registry | Cluster was onboarded before ClusterKubeconfig controller existed, or CRD creation failed |
| Cluster only in CRD | Registry upload failed or kubeconfig-generator is not configured for this cluster |

---

## Scripts

### compare_crd_vs_registry.go

Fetches `ClusterKubeconfig` CRDs from the Greenhouse management cluster and the
kubectl-registry JSON API, then reports field-level differences (server URL, CA cert,
OIDC config) and clusters present in only one source.

```bash
go run hack/compare_crd_vs_registry.go \
  [--kubeconfig ~/.kube/config] \
  [--context    greenhouse-p-eu-de-1] \
  [--namespace  sci] \
  [--registry   https://kubectl-registry-replica.eu-nl-1.cloud.sap/api/latest] \
  [--show-matches]
```

Use the `/compare-crd-registry` slash command for a structured report with actionable
guidance. See `.claude/commands/compare-crd-registry.md`.

### compare_kubeconfigs.go

Compares two kubeconfig files locally (old vs new) and groups clusters by the type of
change (CA, server URL, OIDC, exec args).

```bash
go run hack/compare_kubeconfigs.go --old <path> --new <path>
```
