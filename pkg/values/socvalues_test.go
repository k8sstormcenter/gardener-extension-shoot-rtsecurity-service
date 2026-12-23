// SPDX-License-Identifier: Apache-2.0

package values

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func renderSOCChart(t *testing.T, setArgs ...string) string {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	chartDir := filepath.Join("..", "..", "charts", "internal", "soc")
	args := append([]string{"template", "soc", chartDir}, setArgs...)
	out, err := exec.Command("helm", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template failed: %v\n%s", err, string(out))
	}
	return string(out)
}

func TestChartExternalModeDefaults(t *testing.T) {
	out := renderSOCChart(t,
		"--set", "pixie.cloudAddr=withpixie.ai:443",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "credentials.pixieApiKey=dummy-api-key",
	)
	for _, want := range []string{
		"name: pixie-vizier-workload-profile-reader",
		"PL_WORKLOAD_PROFILE_GROUP",
		"profiles.sbob",
		"name: bob-auto-sbob",
		"DNS answer outside the profiled addresses",
		"docker.io/tanzeee/adaptive-export:0.16.99-rc8@sha256:770899ae9357410331d9f32ee6e5202d88916c477a2fc7692411d2d306ad9907",
		"docker.io/tanzeee/dx-daemon:0.6.0-active-rc132-rc1@sha256:2b6dc7866f46542a7d0730a4d1cb78bc982636c5d08190657f2d91d1d6758ea8",
		"docker.io/entlein/duckling:v0.1.0-lts288-auto-rc6@sha256:4b4f14b85e6ea781c41629e1df3cf710c98063dd7dea942d16efc5a411043acd",
		`"eventDedup": {"enabled": false}`,
		`"fim": {"dedupConfig": {"dedupEnabled": false}}`,
		"value: 100000100",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("external render missing %q", want)
		}
	}
	if strings.Contains(out, "globalDefault: false") {
		t.Errorf("bob-critical PriorityClass should omit globalDefault: false")
	}
	if strings.Contains(out, "name: vizier-pem\n") {
		t.Errorf("external render should not contain standalone vizier-pem DaemonSet")
	}
	if strings.Contains(out, "DX_STANDALONE_PEM") {
		t.Errorf("external render should not set DX_STANDALONE_PEM")
	}
	if strings.Contains(out, "ingest_writer/grants/query:") && strings.Contains(out, "DROP DATABASE") {
		t.Errorf("ingest_writer grants must never include DROP DATABASE")
	}
	if !strings.Contains(out, "memory: 1536Mi") {
		t.Errorf("expected dx default memory limit 1536Mi")
	}
	for _, doc := range strings.Split(out, "---") {
		if strings.Contains(doc, "kind: DaemonSet") && strings.Contains(doc, "name: dx-daemon") && strings.Contains(doc, "operator: Exists") {
			t.Errorf("dx-daemon DaemonSet should not include hardcoded operator: Exists toleration by default")
		}
		if strings.Contains(doc, "kind: DaemonSet") && strings.Contains(doc, "name: adaptive-export") && strings.Contains(doc, "operator: Exists") {
			t.Errorf("adaptive-export DaemonSet should not include hardcoded operator: Exists toleration by default")
		}
	}
}

func TestChartStandalonePemMode(t *testing.T) {
	// Must render cleanly with NO cloudAddr, NO pixieDeployKey, and NO pixieApiKey.
	out := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
	)
	for _, want := range []string{
		"name: vizier-pem",
		"ghcr.io/k8sstormcenter/vizier-pem_image:0.14.23-beta.5@sha256:ec2f5b9ad71df4d76af6a260e1a28ca61cefd5d5f4fe9debb1ab7df1c0b82d6c",
		"PL_STANDALONE_PEM",
		"DX_STANDALONE_PEM",
		"ADAPTIVE_MUTATION_ADDR",
		"standalone-pem",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("standalone-pem render missing %q", want)
		}
	}
	for _, forbid := range []string{
		"kind: Vizier\n",
		"name: vizier-operator",
		"name: viziers.px.dev",
		"name: pl-adaptive-export-secrets",
		"name: pl-cluster-secrets",
		"name: service-tls-certs",
	} {
		if strings.Contains(out, forbid) {
			t.Errorf("standalone-pem render should not contain %q", forbid)
		}
	}
}

func TestChartBobAutoSBoBDisabled(t *testing.T) {
	out := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "bobAutoSBoB.enabled=false",
	)
	if strings.Contains(out, "name: bob-auto-sbob") {
		t.Errorf("render with bobAutoSBoB.enabled=false should omit bob-auto-sbob")
	}
}

func TestChartAedxTolerations(t *testing.T) {
	out := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "aedx.tolerations[0].key=soc-node",
		"--set", "aedx.tolerations[0].operator=Equal",
		"--set", "aedx.tolerations[0].value=true",
		"--set", "aedx.tolerations[0].effect=NoSchedule",
	)
	if count := strings.Count(out, "key: soc-node"); count != 2 {
		t.Errorf("expected aedx.tolerations on both adaptive-export and dx-daemon (2 occurrences), got %d", count)
	}
}

func TestChartWipeState(t *testing.T) {
	disabled := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
	)
	if strings.Contains(disabled, "soc-wipe-state-") {
		t.Errorf("render with empty wipeState.generation should omit wipe job")
	}

	if _, err := exec.LookPath("helm"); err == nil {
		chartDir := filepath.Join("..", "..", "charts", "internal", "soc")
		if out, err := exec.Command("helm", "template", "soc", chartDir,
			"--set", "pixie.mode=standalone-pem",
			"--set", "pixie.clusterName=test-shoot",
			"--set", "wipeState.generation=clean-1",
		).CombinedOutput(); err == nil {
			t.Errorf("expected wipeState.generation without recorded=true to fail render, got:\n%s", string(out))
		}
		if out, err := exec.Command("helm", "template", "soc", chartDir,
			"--set", "pixie.mode=standalone-pem",
			"--set", "pixie.clusterName=test-shoot",
			"--set", "clickhouse.deployOperator=false",
			"--set", "clickhouse.central.host=ch.example",
			"--set", "wipeState.generation=clean-1",
			"--set", "wipeState.recorded=true",
			"--set", "wipeState.forensicDb=true",
		).CombinedOutput(); err == nil {
			t.Errorf("expected wipeState.forensicDb=true with deployOperator=false to fail render, got:\n%s", string(out))
		}
	}

	enabled := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "wipeState.generation=clean-1",
		"--set", "wipeState.recorded=true",
	)
	for _, want := range []string{
		"name: soc-wipe-state-",
		"name: soc-wipe-state-ch-",
		"soc-wipe-state-ledger",
		"pods/exec",
		`resources.gardener.cloud/ignore: "true"`,
		"resources.gardener.cloud/keep-object: \"true\"",
		"DROP DATABASE IF EXISTS forensic_db",
		"MAX_DB_GIB",
		"meta_replicas",
		"desiredNumberScheduled",
	} {
		if !strings.Contains(enabled, want) {
			t.Errorf("wipeState render missing %q", want)
		}
	}
	if strings.Contains(enabled, "kind: ConfigMap\nmetadata:\n  name: soc-wipe-state-ledger") {
		t.Errorf("soc-wipe-state-ledger must not be rendered as chart YAML")
	}
}
