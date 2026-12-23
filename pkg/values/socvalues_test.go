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
		"docker.io/tanzeee/adaptive-export:0.16.99-rc6@sha256:a9ae80f53714aa84dc35247a7716716a58caa1efe3173beb9112a8f8794359a9",
		"docker.io/tanzeee/dx-daemon:0.6.0-active-rc130-rc1@sha256:b565f9c0fc8f1c06449b6792a42678fb4182677d700ebc35137d8868e6b83595",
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
}

func TestChartStandalonePemMode(t *testing.T) {
	// Must render cleanly with NO cloudAddr, NO pixieDeployKey, and NO pixieApiKey.
	out := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
	)
	for _, want := range []string{
		"name: vizier-pem",
		"ghcr.io/k8sstormcenter/vizier-pem_image:0.14.23-beta.4@sha256:d9d3afe138986cb0171f0083a9848c77aa57b2676d7f28b68782a5e80bca60b8",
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

func TestChartWipeState(t *testing.T) {
	disabled := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
	)
	if strings.Contains(disabled, "soc-wipe-state-") {
		t.Errorf("render with empty wipeState.generation should omit wipe job")
	}

	enabled := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "wipeState.generation=clean-1",
	)
	for _, want := range []string{
		"name: soc-wipe-state-",
		`resources.gardener.cloud/ignore: "true"`,
		"DROP DATABASE IF EXISTS forensic_db",
	} {
		if !strings.Contains(enabled, want) {
			t.Errorf("wipeState render missing %q", want)
		}
	}
}
