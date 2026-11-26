# compare-crd-registry

Compare `ClusterKubeconfig` CRDs in the Greenhouse cluster against the kubectl-registry API and report what is **missing** and what is **different**.

## Context

There are two independent kubeconfig providers serving the same clusters:

- **kubectl-registry** (current): `kubeconfig-generator` reads Cluster + Secret resources, uploads kubeconfigs to Swift; `kubectl-registry` serves them as a JSON API. The current CLI tool `u8s` consumes this.
- **ClusterKubeconfig CRDs** (future): The ClusterKubeconfig controller (part of Greenhouse) writes `ClusterKubeconfig` resources. `cloudctl sync` consumes these.

The team is migrating from `u8s` to `cloudctl`. During the transition both providers must serve equivalent data. This command is the primary tool for detecting divergence.

**Key architectural differences that explain common diffs:**

- **CA drift (registry stale)**: kubeconfig-generator only watches `Cluster` objects, not Secrets. Gardener CA rotations are only picked up after a 10-hour resync, or when the `caCrt` in the cluster's Helm values file is updated via PR and secrets-injector re-injects the new value.
- **CA drift (CRD stale)**: The ClusterKubeconfig controller watches Secrets directly, so it picks up CA rotations automatically — if the CRD CA is older, check that secrets-injector has rolled out the new value.
- **OIDC client-id/secret drift**: The two generators are configured with different Secret references for OIDC credentials. A credential rotation on one side will not automatically propagate to the other. If the same cluster appears with different client-ids, check which org's Secret each generator is reading.
- **Coverage gap**: The registry currently has ~579 clusters; CRDs cover ~208. Clusters only in the registry were onboarded before the ClusterKubeconfig controller existed and need CRDs created before cloudctl migration.

For full architecture details see `hack/README.md`.

## Usage

```
/compare-crd-registry [--registry <url>] [--show-matches]
```

**Defaults (always both environments):**
- `--context` → `greenhouse-p-eu-de-1,greenhouse-playground`
- `--namespace` → `sci,sci-demo`
- `--registry` → `https://kubectl-registry-replica.eu-nl-1.cloud.sap/api/latest`
- `--show-matches` → omitted (only show differences)

**Known environments:**
- Production: `greenhouse-p-eu-de-1 / sci`
- Playground: `greenhouse-playground / sci-demo` (same registry, same Swift bucket)

## What this command does

1. **Run the comparison tool** — execute `hack/compare_crd_vs_registry.go` with any user-supplied flags and capture the full output.

2. **Parse the output** — extract three categories:
   - `[DIFF]` clusters — present in both but with field-level differences (server URL, CA cert, OIDC config).
   - `[ONLY IN CRD]` clusters — exist as a CRD in Greenhouse but are **missing** from the registry.
   - `Only reg` summary count — clusters present in the registry but **missing** as a CRD in Greenhouse.
   - `[MATCH]` clusters — only shown when `--show-matches` is passed.

3. **Present a structured report** with:
   - Total counts (registry clusters, CRD clusters, matched, different, only-CRD, only-registry).
   - Table of clusters with differences, showing each changed field with registry vs CRD values.
   - List of clusters only in the CRD (not in the registry).
   - List of clusters only in the registry (not in the CRD).

4. **Classify each diff** using the architecture context above — say which side is likely stale and why, not just that the values differ.

---

## Steps in detail

### 1 — Run the tool

Always pass both environments unless the user explicitly restricts to one:

```bash
go run hack/compare_crd_vs_registry.go \
  --context greenhouse-p-eu-de-1,greenhouse-playground \
  --namespace sci,sci-demo \
  --registry https://kubectl-registry-replica.eu-nl-1.cloud.sap/api/latest \
  [--show-matches]
```

If the user passed extra flags to the skill invocation, forward them verbatim. Always run from the repository root so that Go module resolution works.

If the command fails (e.g. cannot reach the cluster or registry), report the error clearly and stop.

### 2 — Get registry-only cluster names (if count > 0)

The base tool suppresses registry-only names in its output. Note in the report that the tool must be re-run with `--show-matches` to see names. Do not silently skip this gap.

### 3 — Present the report

```
## CRD vs Registry Comparison

### Totals
  Registry clusters : <N>
  CRD clusters      : <N>
  Matched           : <N>
  Different         : <N>
  Only in CRD       : <N>
  Only in registry  : <N>

### Clusters with differences
| Cluster | Field | Registry value | CRD value | Likely cause |
|---------|-------|----------------|-----------|--------------|
| <name>  | ca    | CN=... exp=... | CN=... exp=... | registry stale — CA rotated, kubeconfig-generator 10h window |
...

### Only in CRD (missing from registry)
- <cluster-name>

### Only in registry (missing from CRD)
- <N> clusters — re-run with --show-matches to see names

### Summary / Action items
- <bullet per actionable finding>
```

### 4 — Actionable guidance per diff type

- **CA mismatch, registry older**: kubeconfig-generator has not yet reconciled after a Gardener CA rotation. Check if `caCrt` in the cluster's Helm values file (e.g. `p-eu-de-1/sci/.../values.yaml`) matches the new CA. If not, open a PR to update it. If values.yaml is already correct, the 10-hour resync will fix it, or annotate the Cluster object with `kubeconfig-generator/force-reconcile: <timestamp>` to trigger immediately (blocked by `restricted-su2` on some clusters).
- **CA mismatch, CRD older**: secrets-injector may not yet have rolled out. Check the cluster's Secret `cloud.sap/injected-refs` annotation for the current CA value.
- **OIDC client-id/secret mismatch**: Identify which Secret each generator reads for this cluster. Registry side: check kubeconfig-generator config for the org. CRD side: check `Organization.spec.authentication.oidc.clientIDReference` or the `greenhouse.sap/oidc-override` annotation on the cluster's Secret.
- **Only in CRD**: Greenhouse manages a cluster that the registry doesn't know about — kubeconfig-generator may not be configured for it, or the Swift upload failed.
- **Only in registry**: This cluster will not appear in `cloudctl sync` output. A `ClusterKubeconfig` resource needs to exist before migration. Coverage gap is expected (~371 clusters as of Nov 2026); track progress toward closing it.
