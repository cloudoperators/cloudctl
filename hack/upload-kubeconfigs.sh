#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2025 SAP SE or an SAP affiliate company and Greenhouse contributors
# SPDX-License-Identifier: Apache-2.0
#
# Upload per-cluster kubeconfigs to OpenStack Swift.
#
# Flow:
#   1. Run cloudctl sync to populate a temp kubeconfig with all clusters.
#   2. Fetch the cluster list from Greenhouse (kubectl get cluster).
#   3. For each cluster, extract a single-cluster kubeconfig and upload it
#      to Swift as "<cluster-name>.kubeconfig".
#
# Required env vars (OpenStack credentials):
#   OS_AUTH_URL, OS_USERNAME, OS_PASSWORD, OS_USER_DOMAIN_NAME,
#   OS_PROJECT_ID, OS_REGION_NAME, SWIFT_CONTAINER
#
# Optional env vars:
#   GREENHOUSE_KUBECONFIG   path to Greenhouse kubeconfig (default: ~/.kube/config)
#   GREENHOUSE_CONTEXT      kubeconfig context to use for Greenhouse
#   GREENHOUSE_NAMESPACE    Greenhouse organization namespace (required)
#   CLOUDCTL_PREFIX         cloudctl sync prefix (default: cloudctl)
#   DRY_RUN                 set to "1" to skip upload (files are still written)

set -euo pipefail

# ── helpers ────────────────────────────────────────────────────────────────────

log()  { echo "[$(date -u +%H:%M:%S)] $*" >&2; }
die()  { echo "ERROR: $*" >&2; exit 1; }

require() {
  for cmd in "$@"; do
    command -v "$cmd" &>/dev/null || die "required command not found: $cmd"
  done
}

# ── defaults ───────────────────────────────────────────────────────────────────

GREENHOUSE_KUBECONFIG="${GREENHOUSE_KUBECONFIG:-${HOME}/.kube/config}"
GREENHOUSE_CONTEXT="${GREENHOUSE_CONTEXT:-}"
GREENHOUSE_NAMESPACE="${GREENHOUSE_NAMESPACE:-}"
CLOUDCTL_PREFIX="${CLOUDCTL_PREFIX:-cloudctl}"
DRY_RUN="${DRY_RUN:-0}"

# ── preflight ──────────────────────────────────────────────────────────────────

require cloudctl kubectl swift

[[ -n "${GREENHOUSE_NAMESPACE}" ]]  || die "GREENHOUSE_NAMESPACE is required"
[[ -n "${SWIFT_CONTAINER:-}" ]]     || die "SWIFT_CONTAINER is required"
[[ -n "${OS_AUTH_URL:-}" ]]         || die "OS_AUTH_URL is required"
[[ -n "${OS_USERNAME:-}" ]]         || die "OS_USERNAME is required"
[[ -n "${OS_PASSWORD:-}" ]]         || die "OS_PASSWORD is required"
[[ -n "${OS_USER_DOMAIN_NAME:-}" ]] || die "OS_USER_DOMAIN_NAME is required"
[[ -n "${OS_PROJECT_ID:-}" ]]       || die "OS_PROJECT_ID is required"
[[ -n "${OS_REGION_NAME:-}" ]]      || die "OS_REGION_NAME is required"

# ── temp workspace ─────────────────────────────────────────────────────────────

WORKDIR="$(mktemp -d)"
trap 'rm -rf "${WORKDIR}"' EXIT

MERGED_KUBECONFIG="${WORKDIR}/merged.kubeconfig"

# ── step 1: sync ───────────────────────────────────────────────────────────────

log "Running cloudctl sync for namespace=${GREENHOUSE_NAMESPACE} ..."

sync_args=(
  sync
  --greenhouse-cluster-kubeconfig "${GREENHOUSE_KUBECONFIG}"
  --greenhouse-cluster-namespace  "${GREENHOUSE_NAMESPACE}"
  --remote-cluster-kubeconfig     "${MERGED_KUBECONFIG}"
  --prefix                        "${CLOUDCTL_PREFIX}"
)
[[ -n "${GREENHOUSE_CONTEXT}" ]] && sync_args+=(--greenhouse-cluster-context "${GREENHOUSE_CONTEXT}")

cloudctl "${sync_args[@]}"
log "sync complete → ${MERGED_KUBECONFIG}"

# ── step 2: cluster list from Greenhouse ──────────────────────────────────────

log "Fetching cluster list from Greenhouse ..."

kubectl_args=(
  --kubeconfig "${GREENHOUSE_KUBECONFIG}"
  --namespace  "${GREENHOUSE_NAMESPACE}"
)
[[ -n "${GREENHOUSE_CONTEXT}" ]] && kubectl_args+=(--context "${GREENHOUSE_CONTEXT}")

mapfile -t CLUSTERS < <(
  kubectl "${kubectl_args[@]}" get cluster \
    -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null
)

[[ ${#CLUSTERS[@]} -gt 0 ]] || die "no clusters found in namespace ${GREENHOUSE_NAMESPACE}"
log "Found ${#CLUSTERS[@]} cluster(s): ${CLUSTERS[*]}"

# ── step 3: extract + upload each cluster ─────────────────────────────────────

FAILED=()

for cluster in "${CLUSTERS[@]}"; do
  context_name="${CLOUDCTL_PREFIX}-${cluster}"
  out_file="${WORKDIR}/${cluster}.kubeconfig"

  # Extract a single-context kubeconfig for this cluster.
  # --minify removes all other clusters/users/contexts.
  if ! KUBECONFIG="${MERGED_KUBECONFIG}" kubectl config view \
      --context "${context_name}" \
      --minify \
      --flatten \
      --output yaml > "${out_file}" 2>/dev/null; then
    log "WARN: context '${context_name}' not found in merged kubeconfig, skipping ${cluster}"
    continue
  fi

  object_name="${cluster}.kubeconfig"
  log "Uploading ${object_name} ($(wc -c < "${out_file}") bytes) ..."

  if [[ "${DRY_RUN}" == "1" ]]; then
    log "  DRY_RUN: would upload ${out_file} → swift://${SWIFT_CONTAINER}/${object_name}"
    continue
  fi

  if swift upload \
      --os-auth-url          "${OS_AUTH_URL}" \
      --os-username          "${OS_USERNAME}" \
      --os-password          "${OS_PASSWORD}" \
      --os-user-domain-name  "${OS_USER_DOMAIN_NAME}" \
      --os-project-id        "${OS_PROJECT_ID}" \
      --os-region-name       "${OS_REGION_NAME}" \
      --object-name          "${object_name}" \
      "${SWIFT_CONTAINER}" \
      "${out_file}"; then
    log "  uploaded ${object_name}"
  else
    log "  ERROR: upload failed for ${cluster}"
    FAILED+=("${cluster}")
  fi
done

# ── summary ───────────────────────────────────────────────────────────────────

if [[ ${#FAILED[@]} -gt 0 ]]; then
  die "upload failed for: ${FAILED[*]}"
fi

log "Done. All kubeconfigs uploaded to Swift container '${SWIFT_CONTAINER}'."
