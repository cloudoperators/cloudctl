package main

import (
	"flag"
	"fmt"
	"sort"
	"strings"

	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
)

type Change struct {
	Field string
	Diff  string
}

func main() {
	oldPath := flag.String("old", "", "Path to the old kubeconfig file")
	newPath := flag.String("new", "", "Path to the new kubeconfig file")
	flag.Parse()

	if *oldPath == "" || *newPath == "" {
		fmt.Println("Usage: go run hack/compare_kubeconfigs.go --old <old-config> --new <new-config>")
		return
	}

	oldConfig, err := clientcmd.LoadFromFile(*oldPath)
	if err != nil {
		fmt.Printf("Error loading old config: %v\n", err)
		return
	}

	newConfig, err := clientcmd.LoadFromFile(*newPath)
	if err != nil {
		fmt.Printf("Error loading new config: %v\n", err)
		return
	}

	// Map to group clusters by their set of changes
	// Key: string representation of sorted changes
	// Value: slice of cluster names
	groups := make(map[string][]string)
	// Map to store the actual changes for each group key
	groupChanges := make(map[string][]Change)

	for contextName, newCtx := range newConfig.Contexts {
		oldCtx := findOldContext(contextName, oldConfig, newCtx)
		if oldCtx == nil {
			continue
		}

		changes := compareDetails(newCtx, oldCtx, newConfig, oldConfig)
		if len(changes) == 0 {
			continue
		}

		changeKey := serializeChanges(changes)
		groups[changeKey] = append(groups[changeKey], contextName)
		groupChanges[changeKey] = changes
	}

	printTable(groups, groupChanges)
}

func findOldContext(newName string, oldConfig *api.Config, newCtx *api.Context) *api.Context {
	// Try exact match first
	if ctx, ok := oldConfig.Contexts[newName]; ok {
		return ctx
	}

	// Try matching by cluster name suffix (the part after the last colon)
	newClusterName := newCtx.Cluster
	if strings.Contains(newClusterName, ":") {
		parts := strings.Split(newClusterName, ":")
		newClusterName = parts[len(parts)-1]
	}

	for _, oldCtx := range oldConfig.Contexts {
		oldClusterName := oldCtx.Cluster
		if strings.Contains(oldClusterName, ":") {
			parts := strings.Split(oldClusterName, ":")
			oldClusterName = parts[len(parts)-1]
		}
		if oldClusterName == newClusterName {
			return oldCtx
		}
	}

	return nil
}

func compareDetails(newCtx, oldCtx *api.Context, newConfig, oldConfig *api.Config) []Change {
	var changes []Change

	newCluster := newConfig.Clusters[newCtx.Cluster]
	oldCluster := oldConfig.Clusters[oldCtx.Cluster]

	if newCluster != nil && oldCluster != nil {
		if string(newCluster.CertificateAuthorityData) != string(oldCluster.CertificateAuthorityData) {
			changes = append(changes, Change{
				Field: "Cluster CA Data",
				Diff:  "- <old CA data>\n+ <new CA data>",
			})
		}
		if newCluster.Server != oldCluster.Server {
			changes = append(changes, Change{
				Field: "Cluster Server URL",
				Diff:  fmt.Sprintf("- %s\n+ %s", oldCluster.Server, newCluster.Server),
			})
		}
	}

	newUser := newConfig.AuthInfos[newCtx.AuthInfo]
	oldUser := oldConfig.AuthInfos[oldCtx.AuthInfo]

	if newUser != nil && oldUser != nil {
		// Compare Exec configuration
		if newUser.Exec != nil && oldUser.Exec != nil {
			if newUser.Exec.Command != oldUser.Exec.Command {
				changes = append(changes, Change{
					Field: "Exec Command",
					Diff:  fmt.Sprintf("- %s\n+ %s", oldUser.Exec.Command, newUser.Exec.Command),
				})
			}
			if !equalSliceIgnoreOrder(newUser.Exec.Args, oldUser.Exec.Args) {
				changes = append(changes, Change{
					Field: "Exec Args",
					Diff:  makeDiff(oldUser.Exec.Args, newUser.Exec.Args),
				})
			}
			if !equalEnv(newUser.Exec.Env, oldUser.Exec.Env) {
				changes = append(changes, Change{
					Field: "Exec Env",
					Diff:  "Environment variables changed",
				})
			}
		}

		// Compare Auth Provider
		newProv := ""
		if newUser.AuthProvider != nil {
			newProv = newUser.AuthProvider.Name
		}
		oldProv := ""
		if oldUser.AuthProvider != nil {
			oldProv = oldUser.AuthProvider.Name
		}

		if newProv != oldProv {
			changes = append(changes, Change{
				Field: "Auth Provider",
				Diff:  fmt.Sprintf("- %s\n+ %s", oldProv, newProv),
			})
		}

		// Compare OIDC details if both are OIDC
		if newProv == "oidc" && newUser.AuthProvider != nil {
			newConfigMap := newUser.AuthProvider.Config
			if oldProv == "oidc" && oldUser.AuthProvider != nil {
				oldConfigMap := oldUser.AuthProvider.Config
				fields := []string{"client-id", "idp-issuer-url"}
				for _, f := range fields {
					if newConfigMap[f] != oldConfigMap[f] {
						changes = append(changes, Change{
							Field: fmt.Sprintf("OIDC %s", f),
							Diff:  fmt.Sprintf("- %s\n+ %s", oldConfigMap[f], newConfigMap[f]),
						})
					}
				}
			} else if oldProv == "" && oldUser.Exec != nil {
				changes = append(changes, Change{
					Field: "OIDC Configuration",
					Diff:  "+ client-id\n+ idp-issuer-url",
				})
			}
		}
	}

	return changes
}

func makeDiff(old, new []string) string {
	var diff []string
	for _, o := range old {
		found := false
		for _, n := range new {
			if o == n {
				found = true
				break
			}
		}
		if !found {
			diff = append(diff, "- "+o)
		}
	}
	for _, n := range new {
		found := false
		for _, o := range old {
			if n == o {
				found = true
				break
			}
		}
		if !found {
			diff = append(diff, "+ "+n)
		}
	}
	return strings.Join(diff, "\n")
}

func serializeChanges(changes []Change) string {
	var s []string
	for _, c := range changes {
		s = append(s, fmt.Sprintf("%s|%s", c.Field, c.Diff))
	}
	sort.Strings(s)
	return strings.Join(s, ";")
}

func equalSliceIgnoreOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := make(map[string]int)
	for _, x := range a {
		m[x]++
	}
	for _, x := range b {
		if m[x] == 0 {
			return false
		}
		m[x]--
	}
	return true
}

func equalEnv(a, b []api.ExecEnvVar) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Value != b[i].Value {
			return false
		}
	}
	return true
}

func printTable(groups map[string][]string, groupChanges map[string][]Change) {
	fmt.Printf("| %-40s | %-20s | %-60s |\n", "CLUSTERS", "CHANGE", "DIFF")
	fmt.Printf("|%s|%s|%s|\n", strings.Repeat("-", 42), strings.Repeat("-", 22), strings.Repeat("-", 62))

	// Sort keys for deterministic output
	var keys []string
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		clusters := groups[k]
		changes := groupChanges[k]
		sort.Strings(clusters)

		for i, c := range changes {
			diffLines := strings.Split(c.Diff, "\n")
			cl := []string{}
			if i == 0 {
				cl = clusters
			}

			n := len(diffLines)
			if len(cl) > n {
				n = len(cl)
			}

			for j := 0; j < n; j++ {
				cStr := ""
				if j < len(cl) {
					cStr = cl[j]
				}
				fStr := ""
				if j == 0 {
					fStr = c.Field
				}
				dStr := ""
				if j < len(diffLines) {
					dStr = diffLines[j]
				}
				fmt.Printf("| %-40s | %-20s | %-60s |\n", cStr, fStr, dStr)
			}
		}
		fmt.Printf("|%s|%s|%s|\n", strings.Repeat("-", 42), strings.Repeat("-", 22), strings.Repeat("-", 62))
	}
}
