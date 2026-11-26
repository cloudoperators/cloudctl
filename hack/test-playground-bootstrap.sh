#!/usr/bin/env bash
# Test bootstrap + sync against greenhouse-playground / sci-demo namespace.
set -euo pipefail

GH_KUBECONFIG=/tmp/test-cloudctl-greenhouse.kubeconfig
REMOTE_KUBECONFIG=/tmp/test-cloudctl-remote.kubeconfig

echo "=== Installing cloudctl (from README) ==="
# curl -Lo cloudctl https://github.com/cloudoperators/cloudctl/releases/latest/download/cloudctl-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m)
# chmod +x cloudctl
# sudo mv cloudctl /usr/local/bin/
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
curl -fsSL "https://github.com/cloudoperators/cloudctl/releases/latest/download/cloudctl_${OS}_${ARCH}.tar.gz" \
  | tar -xz -C /tmp cloudctl
CLOUDCTL=/tmp/cloudctl
chmod +x "$CLOUDCTL"
"$CLOUDCTL" version

rm -f "$GH_KUBECONFIG" "$REMOTE_KUBECONFIG"
touch "$GH_KUBECONFIG" "$REMOTE_KUBECONFIG"

echo "=== Step 1: bootstrap ==="
"$CLOUDCTL" bootstrap \
  --greenhouse-server=https://api.playground.greenhouse.shoot.canary.k8s-hana.ondemand.com \
  --greenhouse-org=sci \
  --greenhouse-idp-issuer-url=https://auth.greenhouse-playground.eu-nl-1.cloud.sap \
  --greenhouse-client-id=greenhouse \
  --greenhouse-extra-scopes=profile,email,groups,offline_access \
  --greenhouse-ca-data="LS0tLS1CRUdJTiBDRVJUSUZJQ0FURS0tLS0tCk1JSUVCRENDQW15Z0F3SUJBZ0lRTG1PekliQlg2OTR5TGlZZFVCeFFFakFOQmdrcWhraUc5dzBCQVFzRkFEQWMKTVJvd0dBWURWUVFERXhGallTMW1OakF6TW1WaE1DMDFZbU5sT1RBZUZ3MHlOakV4TVRneE9UUXlOVE5hRncwegpOakV4TVRneE9UUXpOVE5hTUJ3eEdqQVlCZ05WQkFNVEVXTmhMV1kyTURNeVpXRXdMVFZpWTJVNU1JSUJvakFOCkJna3Foa2lHOXcwQkFRRUZBQU9DQVk4QU1JSUJpZ0tDQVlFQThqY2pYdDlkTFBnNHB0OG15MFJjZTRFNWFNNncKTTBabnJUbmM3UjI4cGRXeUQrQTNSOHhXaUFXSS9QYnJDaFAyWHhjdGg0eVBWUndHWW9IeEFFQUZLK0ZyRTM3TwpHNXZHSmxsaGxGVlJ4THBvVVlsUHJaTktic1ZJbElKMHE1RDRIS2d5NU15azNudmR4REtRQzNRa2srWGtoUGlFCksrYlJnbExHWHNZaW4yRm9JcGxvTSsyTldlS3N5WmVPclRNQnhXS3g4SW9LTGxOZUp2S0JSbUhaaVdvZ1dya1YKYjRGVTJ2TkVHM2ExQysvRUZseEdQTms0WTZsT1RmKy9yVTZ5SDFJdnZ0c2hQcGJacEUyMXhJSmYydWV4S0RvaQpIQzN3MGN4aHdFNVpJRmdQcFpEUnBTRGxIVDVkTWpIbFQ5dVhGelJ3YnE0YnVuL1JOWU0xYTMwWnBsd29Na1dTCnA2U29RS29ET2o2RWkzMCsyOXlxNmtHYWxWWmlwMk14MVp2MEdHOHAxR2NWeFhuaGt6aHBQNkJveHVydzFhc0QKZTNqY1lyb2xzdU11cUhPTzB1NFV4ZndRNWJwM2lpY29ET2VYMDQ0eSt4M0ZWaXZqaWJEZ3Q0d3c5a3ZXZC9tZwpOQXZMT2lmVFJXd3JLSjlYdmZmSjJHUjNEVnlwYkxwZXdobmJBZ01CQUFHalFqQkFNQTRHQTFVZER3RUIvd1FFCkF3SUJwakFQQmdOVkhSTUJBZjhFQlRBREFRSC9NQjBHQTFVZERnUVdCQlRtenhMY2orSGR0Rkk3OVA2amRPRGsKQ1lqOHFqQU5CZ2txaGtpRzl3MEJBUXNGQUFPQ0FZRUEyVUQrNk5GYU1Xcm40b21MZG9rSm1RZWdNKzlkWkFYaAo3RjRHN24rcXUyaGNVTnNNQ2lYZzV4T3VpejZzcWNRM0FXeUduWEEra0k5c2piQ3JlbmE1NnA4YS9NeEVlWjdmCmEyOVdkUmhBZ3p3RDBrY1Btamg0VVkyeWo1R3FZVnI3VGo3RW1Ic01YYnNTdzBNdEJZN081TW11Y1dUcm9zOU0KYmRBbFU5eGt4Zm5GZ0ZzK2NsODh2M1BsVTgxR3dRQ0tKaTkxUWVBanNFN05lNVY4MWQrOFJlYjFNUXZIVGxoZApaUno1OUl0K2d4dnBCUEpoTmtzMElYZ3MyUW11QVdMczQ3WUk2TjJnM1RKT3gyZkh6Z2FDSUE2dlc0aDRvRmF1ClFKemNIeS9BbU9lWW5nQVFhRnU1Wm00L1hZZDgrbERwRVpyemZyYzVHcW1UeSt5cXI3U3hSdndSR1JWYzR6UTYKRHZhSURyV1BUSm9DdGZyZTcrMEp1NGN0eWR1aHpoUVBudHF2MlRHRnJjOU9lTDdXQ2pvVmxNWEVRWEx5M1ZhVQpCK1plVVdGdGRaTE1rczM2QXZ1TGNoTnNvMkxsSlBWTG9iOFhtSEZWWFpnZWdLVWtzaDczVVJ5cmRQc0N2R3oxCk83NFNvelUzR1N6RzNYTVNkcWcycXNlN0RibVlHQjBNCi0tLS0tRU5EIENFUlRJRklDQVRFLS0tLS0KCg==" \
  --auth-type=exec-plugin \
  --context-name=greenhouse-playground \
  --set-current-context \
  --kubeconfig="$GH_KUBECONFIG"

echo ""
echo "=== Step 2: verify bootstrap context ==="
kubectl --kubeconfig="$GH_KUBECONFIG" config get-contexts

echo ""
echo "=== Step 3: sync ==="
"$CLOUDCTL" sync \
  --greenhouse-cluster-kubeconfig="$GH_KUBECONFIG" \
  --greenhouse-cluster-context=greenhouse-playground \
  --greenhouse-cluster-namespace=sci-demo \
  --remote-cluster-kubeconfig="$REMOTE_KUBECONFIG"

echo ""
echo "=== Step 4: list synced contexts ==="
kubectl --kubeconfig="$REMOTE_KUBECONFIG" config get-contexts

echo ""
echo "=== Step 5: get ns on g-qa-de-1 ==="
kubectl --kubeconfig="$REMOTE_KUBECONFIG" --context g-qa-de-1 get ns
