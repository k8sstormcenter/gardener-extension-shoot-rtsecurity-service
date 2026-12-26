package v1alpha1

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestDecodeValues(t *testing.T) {
	raw := []byte(`
apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1
kind: SOCConfig
mode: full
pixie:
  mode: standalone-pem
  pemMemoryLimit: 2Gi
  standalonePem:
    tableStoreLimitMB: 512
    bpfLoopLimit: 45
    enableTLSTracing: true
clickhouse:
  centralHost: ch.forensic.example
  retentionHours: 72
  alertRetentionDays: 1
  memoryLimit: 6Gi
detection:
  mode: enforce
  rules: ["Exec to pod"]
components:
  kubescape: true
  bobAutoSBoB: false
credentials:
  pixieApiKey: my-key-ref
tolerations:
  - key: security-only
    operator: Equal
    value: "true"
    effect: NoSchedule
wipeState:
  generation: 2026-12-23-clean1
  recorded: true
  maxDatabaseGiB: 5
  forensicDb: true
  pixieMetadata: false
  learnedProfiles: true
adaptiveExport:
  migrateEngines: false
  dentryWritesStanding: false
dx:
  extraEnv:
    - name: LOG_LEVEL
      value: debug
    - name: CUSTOM_FLAG
      value: "true"
images:
  nodeAgent: example/agent:1
`)
	cfg, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	v := cfg.Values()
	ch := v["clickhouse"].(map[string]any)
	if ch["mode"] != "central" || ch["retentionHours"] != 72 || ch["alertRetentionDays"] != 1 || ch["central"].(map[string]any)["host"] != "ch.forensic.example" {
		t.Fatalf("clickhouse values: %v", ch)
	}
	chRes := ch["resources"].(map[string]any)["limits"].(map[string]any)
	if chRes["memory"] != "6Gi" {
		t.Fatalf("clickhouse memory limit: %v", chRes)
	}
	px := v["pixie"].(map[string]any)
	if px["mode"] != "standalone-pem" || px["pemMemoryLimit"] != "2Gi" {
		t.Fatalf("pixie values: %v", px)
	}
	sp := px["standalonePem"].(map[string]any)
	if sp["tableStoreLimitMB"] != 512 || sp["bpfLoopLimit"] != 45 || sp["enableTLSTracing"] != true {
		t.Fatalf("pixie.standalonePem values: %v", sp)
	}
	ks := v["kubescape"].(map[string]any)
	if ks["mode"] != "enforce" || len(ks["rules"].([]string)) != 1 {
		t.Fatalf("kubescape values: %v", ks)
	}
	if v["kubescape"].(map[string]any)["enabled"] != true {
		t.Fatalf("components: %v", v["kubescape"])
	}
	if v["bobAutoSBoB"].(map[string]any)["enabled"] != false {
		t.Fatalf("bobAutoSBoB: %v", v["bobAutoSBoB"])
	}
	if v["images"].(map[string]any)["nodeAgent"] != "example/agent:1" {
		t.Fatalf("images: %v", v["images"])
	}
	if *cfg.Credentials.PixieAPIKey != "my-key-ref" {
		t.Fatal("credentials")
	}
	ws := v["wipeState"].(map[string]any)
	if ws["generation"] != "2026-12-23-clean1" || ws["recorded"] != true || ws["maxDatabaseGiB"] != 5 || ws["forensicDb"] != true || ws["pixieMetadata"] != false || ws["learnedProfiles"] != true {
		t.Fatalf("wipeState values: %v", ws)
	}
	if _, ok := v["aedx"].(map[string]any)["tolerations"]; !ok {
		t.Fatalf("expected aedx.tolerations to be set: %v", v["aedx"])
	}
	if v["adaptiveExport"].(map[string]any)["migrateEngines"] != false {
		t.Fatalf("expected adaptiveExport.migrateEngines=false: %v", v["adaptiveExport"])
	}
	if v["adaptiveExport"].(map[string]any)["dentryWritesStanding"] != false {
		t.Fatalf("expected adaptiveExport.dentryWritesStanding=false: %v", v["adaptiveExport"])
	}
	dxVals, ok := v["dx"].(map[string]any)
	if !ok {
		t.Fatalf("expected dx values to be set: %v", v)
	}
	if _, ok := dxVals["extraEnv"]; !ok {
		t.Fatalf("expected dx.extraEnv to be set: %v", dxVals)
	}
}

func TestDecodeRejects(t *testing.T) {
	for _, raw := range []string{
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\nmode: full\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\ndetection: {mode: loud}\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\nbogus: 1\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\npixie: {mode: invalid}\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\nwipeState: {generation: clean1}\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\nwipeState: {generation: clean1, recorded: false}\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\nclickhouse: {alertRetentionDays: 0}\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\nclickhouse: {alertRetentionDays: -5}\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\nclickhouse: {memoryLimit: not-a-quantity}\n",
		"apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1\nkind: SOCConfig\nclickhouse: {memoryLimit: \"\"}\n",
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, err := Decode([]byte("apiVersion: other.gardener.cloud/v1alpha1\nkind: SomethingElse\n")); err == nil {
		t.Error("accepted a providerConfig of another kind")
	}
}

func TestClickHouseOverridesRenderChart(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	raw := []byte(`
apiVersion: rtsecurity.extensions.gardener.cloud/v1alpha1
kind: SOCConfig
clickhouse:
  alertRetentionDays: 1
  memoryLimit: 6Gi
`)
	cfg, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	valsYAML, err := yaml.Marshal(cfg.Values())
	if err != nil {
		t.Fatal(err)
	}
	valsFile := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(valsFile, valsYAML, 0o600); err != nil {
		t.Fatal(err)
	}
	chartDir := filepath.Join("..", "..", "..", "..", "charts", "internal", "soc")
	outBytes, err := exec.Command(
		"helm", "template", "soc", chartDir,
		"-f", valsFile,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-cluster",
	).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template failed: %v\n%s", err, string(outBytes))
	}
	out := string(outBytes)
	if !strings.Contains(out, "INTERVAL 1 DAY DELETE") {
		t.Errorf("rendered chart missing INTERVAL 1 DAY DELETE")
	}
	foundCHMem := false
	for _, doc := range strings.Split(out, "\n---") {
		if strings.Contains(doc, "kind: ClickHouseInstallation") && strings.Contains(doc, "memory: 6Gi") {
			foundCHMem = true
			break
		}
	}
	if !foundCHMem {
		t.Errorf("rendered ClickHouseInstallation missing memory: 6Gi")
	}
}
