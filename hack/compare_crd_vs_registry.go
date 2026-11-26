// SPDX-FileCopyrightText: 2024 SAP SE or an SAP affiliate company and Greenhouse contributors
// SPDX-License-Identifier: Apache-2.0

// compare_crd_vs_registry fetches ClusterKubeconfig CRDs from a Greenhouse management cluster
// and compares their server URL, CA data, and OIDC auth config against the kubectl-registry
// JSON server.
//
// When --registry is empty the tool runs in CRD-only mode: it lists all ClusterKubeconfig
// resources found in the given namespace without any comparison against a registry.
//
// Usage:
//
//	go run hack/compare_crd_vs_registry.go \
//	  [--kubeconfig ~/.kube/config] \
//	  [--context greenhouse-p-eu-de-1] \
//	  [--namespace sci] \
//	  [--registry https://kubectl-registry-replica.eu-nl-1.cloud.sap/api/latest]
//
// Playground (CRD-only, no registry):
//
//	go run hack/compare_crd_vs_registry.go \
//	  --context greenhouse-playground \
//	  --namespace sci-demo \
//	  --registry ""

package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/cloudoperators/greenhouse/api/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// registryResponse is the top-level JSON returned by the kubectl-registry API.
type registryResponse struct {
	Version int            `json:"version"`
	Config  registryConfig `json:"config"`
}

type registryConfig struct {
	Clusters map[string]registryCluster `json:"clusters"`
	Contexts map[string]registryContext `json:"contexts"`
	Users    map[string]registryUser    `json:"users"`
}

type registryCluster struct {
	Server  string `json:"server"`
	CA      string `json:"certificate-authority"` // PEM text
	Version string `json:"version"`
}

type registryContext struct {
	Cluster string `json:"cluster"`
	User    string `json:"user"`
}

type registryUser struct {
	ClientID               string `json:"client-id"`
	ClientSecret           string `json:"client-secret"`
	IDPIssuerURL           string `json:"idp-issuer-url"`
	ExtraScopes            string `json:"extra-scopes"`
	AuthRequestExtraParams string `json:"auth-request-extra-params"`
}

// diff describes a single field mismatch for a cluster.
type diff struct {
	field    string
	registry string
	crd      string
}

// source identifies which Greenhouse cluster a ClusterKubeconfig came from.
type source struct {
	context   string
	namespace string
}

func main() {
	defaultKubeconfig := os.Getenv("KUBECONFIG")
	if defaultKubeconfig == "" {
		defaultKubeconfig = clientcmd.RecommendedHomeFile
	}
	kubeconfig := flag.String("kubeconfig", defaultKubeconfig, "path to kubeconfig")
	kubectx := flag.String("context", "greenhouse-p-eu-de-1,greenhouse-playground", "comma-separated kubeconfig contexts")
	namespace := flag.String("namespace", "sci,sci-demo", "comma-separated namespaces, matched by position to --context")
	registry := flag.String("registry", "https://kubectl-registry-replica.eu-nl-1.cloud.sap/api/latest", "kubectl-registry JSON endpoint")
	showMatches := flag.Bool("show-matches", false, "also print clusters that match")
	flag.Parse()

	contexts := strings.Split(*kubectx, ",")
	namespaces := strings.Split(*namespace, ",")
	if len(contexts) != len(namespaces) {
		fmt.Fprintf(os.Stderr, "--context and --namespace must have the same number of comma-separated values\n")
		os.Exit(1)
	}

	// Fetch registry once — it covers all environments.
	regData, err := fetchRegistry(*registry)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error fetching registry: %v\n", err)
		os.Exit(1)
	}

	// Fetch CRDs from each context/namespace and merge, tagging each entry with its source.
	type taggedInfo struct {
		clusterInfo
		src source
	}
	allCRDs := make(map[string]taggedInfo)
	for i, ctx := range contexts {
		ns := namespaces[i]
		data, err := fetchCRDs(*kubeconfig, strings.TrimSpace(ctx), strings.TrimSpace(ns))
		if err != nil {
			fmt.Fprintf(os.Stderr, "error fetching CRDs from %s/%s: %v\n", ctx, ns, err)
			os.Exit(1)
		}
		for name, info := range data {
			allCRDs[name] = taggedInfo{clusterInfo: info, src: source{context: strings.TrimSpace(ctx), namespace: strings.TrimSpace(ns)}}
		}
	}

	fmt.Printf("Registry clusters: %d\n", len(regData))
	fmt.Printf("CRD clusters (combined): %d\n\n", len(allCRDs))

	type result struct {
		name   string
		src    source
		diffs  []diff
		onlyIn string
	}

	var results []result

	for name, tagged := range allCRDs {
		reg, ok := regData[name]
		if !ok {
			results = append(results, result{name: name, src: tagged.src, onlyIn: "crd"})
			continue
		}

		var diffs []diff

		if tagged.server != reg.server {
			diffs = append(diffs, diff{field: "server", registry: reg.server, crd: tagged.server})
		}
		if !bytes.Equal(reg.caDER, tagged.caDER) {
			diffs = append(diffs, diff{
				field:    "ca",
				registry: certFingerprintDER(reg.caDER),
				crd:      certFingerprintDER(tagged.caDER),
			})
		}
		for _, f := range []struct{ name, r, c string }{
			{"client-id", reg.oidc.clientID, tagged.oidc.clientID},
			{"client-secret", reg.oidc.clientSecret, tagged.oidc.clientSecret},
			{"idp-issuer-url", reg.oidc.idpIssuerURL, tagged.oidc.idpIssuerURL},
			{"extra-scopes", reg.oidc.extraScopes, tagged.oidc.extraScopes},
			{"auth-request-extra-params", reg.oidc.authRequestExtraParams, tagged.oidc.authRequestExtraParams},
		} {
			if f.r != f.c {
				diffs = append(diffs, diff{field: f.name, registry: orEmpty(f.r), crd: orEmpty(f.c)})
			}
		}

		results = append(results, result{name: name, src: tagged.src, diffs: diffs})
	}

	for name := range regData {
		if _, ok := allCRDs[name]; !ok {
			results = append(results, result{name: name, onlyIn: "registry"})
		}
	}

	sort.Slice(results, func(i, j int) bool { return results[i].name < results[j].name })

	var matched, diffed, onlyCRD, onlyReg int
	for _, r := range results {
		switch {
		case r.onlyIn == "crd":
			onlyCRD++
			fmt.Printf("[ONLY IN CRD]  %-40s  (%s/%s)\n", r.name, r.src.context, r.src.namespace)
		case r.onlyIn == "registry":
			onlyReg++
		case len(r.diffs) == 0:
			matched++
			if *showMatches {
				fmt.Printf("[MATCH]        %-40s  (%s/%s)\n", r.name, r.src.context, r.src.namespace)
			}
		default:
			diffed++
			fmt.Printf("[DIFF] %-40s  (%s/%s)\n", r.name, r.src.context, r.src.namespace)
			for _, d := range r.diffs {
				fmt.Printf("       %-28s  registry: %s\n", d.field, d.registry)
				fmt.Printf("       %-28s       crd: %s\n", d.field, d.crd)
			}
		}
	}

	fmt.Printf("\n--- Summary ---\n")
	fmt.Printf("  Matched   : %d\n", matched)
	fmt.Printf("  Different : %d\n", diffed)
	fmt.Printf("  Only CRD  : %d\n", onlyCRD)
	fmt.Printf("  Only reg  : %d (not shown above)\n", onlyReg)
}

// oidcConfig holds the OIDC fields we compare.
type oidcConfig struct {
	clientID               string
	clientSecret           string
	idpIssuerURL           string
	extraScopes            string
	authRequestExtraParams string
}

// clusterInfo holds the normalised fields we compare.
// caDER holds the raw DER bytes of the CA certificate so both registry (PEM text)
// and CRD (raw []byte from CertificateAuthorityData) can be compared on equal footing.
type clusterInfo struct {
	server string
	caDER  []byte
	oidc   oidcConfig
}

// fetchRegistry downloads the kubectl-registry JSON and extracts cluster+auth data.
// It resolves auth for each cluster by following context → user.
func fetchRegistry(url string) (map[string]clusterInfo, error) {
	hc := &http.Client{Timeout: 30 * time.Second}
	resp, err := hc.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var reg registryResponse
	if err := json.Unmarshal(body, &reg); err != nil {
		return nil, fmt.Errorf("JSON decode: %w", err)
	}

	out := make(map[string]clusterInfo, len(reg.Config.Clusters))
	for clusterName, c := range reg.Config.Clusters {
		info := clusterInfo{server: c.Server}

		// Decode PEM → DER for normalised comparison.
		if block, _ := pem.Decode([]byte(strings.TrimSpace(c.CA))); block != nil {
			info.caDER = block.Bytes
		}

		// Look up context for this cluster to find its user.
		ctx, ok := reg.Config.Contexts[clusterName]
		if ok {
			if u, uok := reg.Config.Users[ctx.User]; uok {
				info.oidc = oidcConfig{
					clientID:               u.ClientID,
					clientSecret:           u.ClientSecret,
					idpIssuerURL:           u.IDPIssuerURL,
					extraScopes:            u.ExtraScopes,
					authRequestExtraParams: u.AuthRequestExtraParams,
				}
			}
		}

		out[clusterName] = info
	}
	return out, nil
}

// fetchCRDs connects to the greenhouse cluster and lists ready ClusterKubeconfigs.
func fetchCRDs(kubeconfigPath, kubectx, namespace string) (map[string]clusterInfo, error) {
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: kubeconfigPath},
		&clientcmd.ConfigOverrides{CurrentContext: kubectx},
	).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("build rest config: %w", err)
	}

	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return nil, fmt.Errorf("add scheme: %w", err)
	}

	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("create client: %w", err)
	}

	var list v1alpha1.ClusterKubeconfigList
	if err := c.List(context.Background(), &list, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("list ClusterKubeconfigs: %w", err)
	}

	out := make(map[string]clusterInfo, len(list.Items))
	for _, ckc := range list.Items {
		// Skip entries with no spec data at all.
		if len(ckc.Spec.Kubeconfig.Clusters) == 0 && len(ckc.Spec.Kubeconfig.AuthInfo) == 0 {
			continue
		}

		info := clusterInfo{}

		for _, cl := range ckc.Spec.Kubeconfig.Clusters {
			info.server = cl.Cluster.Server
			ca := cl.Cluster.CertificateAuthorityData
			if len(ca) > 0 {
				if block, _ := pem.Decode(ca); block != nil {
					info.caDER = block.Bytes
				} else {
					// CA field is set but not a valid PEM block — mark with a sentinel
					// so the diff output shows "(invalid PEM)" rather than "(empty)".
					info.caDER = []byte{0xff}
				}
			}
		}

		// Extract OIDC config from the first user entry with an oidc auth-provider.
		for _, authItem := range ckc.Spec.Kubeconfig.AuthInfo {
			if authItem.AuthInfo.AuthProvider.Name != "oidc" {
				continue
			}
			cfg := authItem.AuthInfo.AuthProvider.Config
			info.oidc = oidcConfig{
				clientID:               cfg["client-id"],
				clientSecret:           cfg["client-secret"],
				idpIssuerURL:           cfg["idp-issuer-url"],
				extraScopes:            cfg["extra-scopes"],
				authRequestExtraParams: cfg["auth-request-extra-params"],
			}
			break
		}

		out[ckc.Name] = info
	}
	return out, nil
}

// certFingerprintDER returns a short human-readable identity for a DER-encoded cert.
// The sentinel value []byte{0xff} means the source had a non-empty but invalid PEM block.
func certFingerprintDER(der []byte) string {
	if len(der) == 0 {
		return "(empty)"
	}
	if len(der) == 1 && der[0] == 0xff {
		return "(invalid PEM)"
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return "(parse error)"
	}
	return fmt.Sprintf("CN=%s expires=%s", cert.Subject.CommonName, cert.NotAfter.Format("2006-01-02"))
}

func orEmpty(s string) string {
	if s == "" {
		return "(empty)"
	}
	return s
}
