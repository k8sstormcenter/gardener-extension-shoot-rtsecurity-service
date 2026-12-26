// SPDX-License-Identifier: Apache-2.0

package values

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"sigs.k8s.io/yaml"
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
		"docker.io/tanzeee/adaptive-export:0.16.99-citadel-rc1@sha256:76d4f1a2fe4305cb2db09e06bcfde44be91d403da7d721c07ba66805bb5b1096",
		"docker.io/tanzeee/dx-daemon:0.6.0-citadel-rc1@sha256:51f988270ac61762f0512d17d5c7b7e3ac97f2e1f7008d837126a9a168d19841",
		"ghcr.io/k8sstormcenter/operator-operator_image:0.2.3-beta.8@sha256:073311f86762bf547f7d65b34702be7ccb9647d226f44e9b0cb860adae5715ac",
		"version: 0.14.23-citadel-rc.4",
		"docker.io/entlein/duckling:v0.1.0-lts293-e193a89c-garble@sha256:a78ee6f628ede5afd797e88afbab61330cfe21f35ee0225dfec0e3a2fff2b2fb",
		`"eventDedup": {"enabled": false}`,
		`"fim": {"dedupConfig": {"dedupEnabled": false}}`,
		`"nestedContainersEnabled": false`,
		`"nestedContainerRules": ["R0010", "R1002", "R1004", "R1005", "R1006", "R1015", "R1032"]`,
		"value: 100000100",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("external render missing %q", want)
		}
	}
	if strings.Contains(out, "globalDefault: false") {
		t.Errorf("bob-critical PriorityClass should omit globalDefault: false")
	}
	if strings.Contains(out, "stirling_bpf_loop_limit") {
		t.Errorf("external render should not hardcode --stirling_bpf_loop_limit")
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
	foundCHDefaultMem := false
	for _, doc := range strings.Split(out, "\n---") {
		if strings.Contains(doc, "kind: ClickHouseInstallation") && strings.Contains(doc, "memory: 4Gi") {
			foundCHDefaultMem = true
			break
		}
	}
	if !foundCHDefaultMem {
		t.Errorf("expected ClickHouseInstallation default memory limit 4Gi")
	}
	for _, forbid := range []string{
		"CREATE TABLE IF NOT EXISTS forensic_db.kubescape_profiles",
		"CREATE TABLE IF NOT EXISTS forensic_db.kubescape_rogueartifacts",
		"CREATE TABLE IF NOT EXISTS forensic_db.kubescape_trust",
	} {
		if strings.Contains(out, forbid) {
			t.Errorf("clickhouse-schema.yaml must not contain stale DDL %q", forbid)
		}
	}
	for _, want := range []string{
		"ALTER TABLE forensic_db.alerts MODIFY TTL toDateTime(timestamp) + INTERVAL 30 DAY DELETE;",
		"ALTER TABLE forensic_db.kubescape_logs MODIFY TTL toDateTime(fromUnixTimestamp64Nano(event_time)) + INTERVAL 30 DAY DELETE;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("clickhouse-schema.yaml missing %q", want)
		}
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
		"ghcr.io/k8sstormcenter/vizier-pem_image:0.14.23-citadel-rc.4@sha256:5916bb745596925296d482979bcff772f9a84c91ea5a02d4c33e486548a01c09",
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
		"stirling_bpf_loop_limit",
	} {
		if strings.Contains(out, forbid) {
			t.Errorf("standalone-pem render should not contain %q", forbid)
		}
	}

	// Explicit bpfLoopLimit still renders --stirling_bpf_loop_limit.
	withLimit := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "pixie.standalonePem.bpfLoopLimit=45",
	)
	if !strings.Contains(withLimit, "--stirling_bpf_loop_limit=45") {
		t.Errorf("standalone-pem render with explicit bpfLoopLimit=45 missing --stirling_bpf_loop_limit=45")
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

func TestWipeStateLearnedProfilesPreservesHelmWrappedUserSBoBs(t *testing.T) {
	realKubectl, err := exec.LookPath("kubectl")
	if err != nil {
		t.Skip("kubectl not installed")
	}
	chartDir := filepath.Join("..", "..", "charts", "internal", "soc")
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	renderedBytes, err := exec.Command(
		"helm", "template", "soc", chartDir,
		"-s", "templates/wipe-state.yaml",
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "wipeState.generation=test-gen-1",
		"--set", "wipeState.recorded=true",
		"--set", "wipeState.forensicDb=false",
		"--set", "wipeState.pixieMetadata=false",
		"--set", "wipeState.learnedProfiles=true",
	).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template failed: %v\n%s", err, string(renderedBytes))
	}

	rendered := string(renderedBytes)
	marker := "- |\n"
	idx := strings.Index(rendered, marker)
	if idx < 0 {
		t.Fatalf("could not locate inline script in rendered wipe-state.yaml:\n%s", rendered)
	}
	rest := rendered[idx+len(marker):]
	var scriptLines []string
	for _, line := range strings.Split(rest, "\n") {
		if strings.TrimSpace(line) == "" {
			scriptLines = append(scriptLines, "")
			continue
		}
		if !strings.HasPrefix(line, "          ") {
			break
		}
		scriptLines = append(scriptLines, strings.TrimPrefix(line, "          "))
	}
	script := strings.Join(scriptLines, "\n")

	var mu sync.Mutex
	var deleted []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/openapi/v3":
			_, _ = w.Write([]byte(`{"paths":{}}`))
		case strings.HasPrefix(r.URL.Path, "/openapi"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
		case r.URL.Path == "/api":
			_, _ = w.Write([]byte(`{"kind":"APIVersions","versions":["v1"],"serverAddressByClientCIDRs":[{"clientCIDR":"0.0.0.0/0","serverAddress":"127.0.0.1"}]}`))
		case r.URL.Path == "/api/v1":
			_, _ = w.Write([]byte(`{"kind":"APIResourceList","groupVersion":"v1","resources":[{"name":"configmaps","singularName":"configmap","shortNames":["cm"],"namespaced":true,"kind":"ConfigMap","verbs":["get","list","create","update","patch","delete"]},{"name":"pods","singularName":"pod","shortNames":["po"],"namespaced":true,"kind":"Pod","verbs":["get","list","delete"]},{"name":"nodes","singularName":"node","shortNames":["no"],"namespaced":false,"kind":"Node","verbs":["get","list","patch"]}]}`))
		case r.URL.Path == "/apis":
			_, _ = w.Write([]byte(`{"kind":"APIGroupList","apiVersion":"v1","groups":[{"name":"apps","versions":[{"groupVersion":"apps/v1","version":"v1"}],"preferredVersion":{"groupVersion":"apps/v1","version":"v1"}},{"name":"profiles.sbob","versions":[{"groupVersion":"profiles.sbob/v1beta1","version":"v1beta1"}],"preferredVersion":{"groupVersion":"profiles.sbob/v1beta1","version":"v1beta1"}}]}`))
		case r.URL.Path == "/apis/apps/v1":
			_, _ = w.Write([]byte(`{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"apps/v1","resources":[{"name":"daemonsets","singularName":"daemonset","shortNames":["ds"],"namespaced":true,"kind":"DaemonSet","verbs":["get","list","patch"]},{"name":"statefulsets","singularName":"statefulset","shortNames":["sts"],"namespaced":true,"kind":"StatefulSet","verbs":["get","list","patch"]}]}`))
		case r.URL.Path == "/apis/profiles.sbob/v1beta1":
			_, _ = w.Write([]byte(`{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"profiles.sbob/v1beta1","resources":[{"name":"runtimeprofiles","singularName":"runtimeprofile","namespaced":true,"kind":"RuntimeProfile","verbs":["get","list","delete"]}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/apis/profiles.sbob/v1beta1/runtimeprofiles":
			_, _ = w.Write([]byte(`{
  "apiVersion": "profiles.sbob/v1beta1",
  "kind": "RuntimeProfileList",
  "items": [
    {
      "apiVersion": "profiles.sbob/v1beta1",
      "kind": "RuntimeProfile",
      "metadata": {
        "namespace": "ns1",
        "name": "p1-learned",
        "annotations": {"sbob/status": "ready"}
      }
    },
    {
      "apiVersion": "profiles.sbob/v1beta1",
      "kind": "RuntimeProfile",
      "metadata": {
        "namespace": "ns1",
        "name": "p2-user-ann",
        "annotations": {"sbob/managed-by": "User", "sbob/status": "ready"}
      }
    },
    {
      "apiVersion": "profiles.sbob/v1beta1",
      "kind": "RuntimeProfile",
      "metadata": {
        "namespace": "ns1",
        "name": "p3-helm-user",
        "labels": {"app.kubernetes.io/managed-by": "Helm"},
        "annotations": {"sbob/managed-by": "User", "sbob/status": "ready"}
      }
    },
    {
      "apiVersion": "profiles.sbob/v1beta1",
      "kind": "RuntimeProfile",
      "metadata": {
        "namespace": "ns1",
        "name": "p4-no-ann-no-status"
      }
    }
  ]
}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/apis/profiles.sbob/v1beta1/namespaces/"):
			mu.Lock()
			deleted = append(deleted, r.URL.Path)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Success"}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/configmaps/soc-wipe-state-ledger"):
			_, _ = w.Write([]byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"soc-wipe-state-ledger","namespace":"pl"},"data":{"db_wiped":"","completed":"","warnings":""}}`))
		case strings.Contains(r.URL.Path, "/configmaps"):
			_, _ = w.Write([]byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"soc-wipe-state-ledger","namespace":"pl"},"data":{"db_wiped":"","completed":"test-gen-1","warnings":""}}`))
		case strings.Contains(r.URL.Path, "/daemonsets/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
		default:
			_, _ = w.Write([]byte(`{"kind":"List","apiVersion":"v1","items":[]}`))
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	kubeconfig := filepath.Join(tmp, "kubeconfig")
	kcfgYAML := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: mock
  cluster:
    server: %s
contexts:
- name: mock
  context:
    cluster: mock
current-context: mock
users: []
`, srv.URL)
	if err := os.WriteFile(kubeconfig, []byte(kcfgYAML), 0o600); err != nil {
		t.Fatalf("write kubeconfig: %v", err)
	}

	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	wrap := fmt.Sprintf("#!/bin/sh\ncase \" $* \" in *\" apply \"*) exec %q \"$@\" --validate=false ;; esac\nexec %q \"$@\"\n", realKubectl, realKubectl)
	if err := os.WriteFile(filepath.Join(binDir, "kubectl"), []byte(wrap), 0o755); err != nil {
		t.Fatalf("write kubectl wrapper: %v", err)
	}

	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"KUBECONFIG="+kubeconfig,
		"HOME="+tmp,
		"WIPE_GEN=test-gen-1",
		"WIPE_GEN_HASH=1234567890",
		"KUBECTL_IMAGE=alpine/k8s:1.34.4",
		"PL_NS=pl",
		"HONEY_NS=honey",
		"CH_NS=clickhouse",
		"MAX_DB_GIB=10",
		"AE_ENABLED=true",
		"DX_ENABLED=true",
		"PIXIE_ENABLED=true",
		"PIXIE_MODE=standalone-pem",
		"WIPE_FORENSIC_DB=false",
		"WIPE_PIXIE_METADATA=false",
		"WIPE_LEARNED_PROFILES=true",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("wipe-state script failed: %v\n%s", err, string(out))
	}

	want := []string{"/apis/profiles.sbob/v1beta1/namespaces/ns1/runtimeprofiles/p1-learned"}
	if !reflect.DeepEqual(deleted, want) {
		t.Fatalf("deleted runtimeprofiles = %v, want %v", deleted, want)
	}
}

func probeHasHandler(p *corev1.Probe) bool {
	return p.HTTPGet != nil || p.Exec != nil || p.TCPSocket != nil || p.GRPC != nil
}

func applyPemPatchAndValidateProbes(patchJSON string) error {
	base := appsv1.DaemonSet{
		Spec: appsv1.DaemonSetSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "pem",
							Image: "ghcr.io/k8sstormcenter/vizier-pem_image:0.14.23-citadel-rc.4",
							ReadinessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									HTTPGet: &corev1.HTTPGetAction{
										Path: "/readyz",
										Port: intstr.FromInt32(8090),
									},
								},
								InitialDelaySeconds: 1,
								PeriodSeconds:       2,
								FailureThreshold:    3,
							},
						},
					},
				},
			},
		},
	}
	origBytes, err := json.Marshal(base)
	if err != nil {
		return err
	}
	mergedBytes, err := strategicpatch.StrategicMergePatch(origBytes, []byte(patchJSON), appsv1.DaemonSet{})
	if err != nil {
		return err
	}
	var merged appsv1.DaemonSet
	if err := json.Unmarshal(mergedBytes, &merged); err != nil {
		return err
	}
	for _, c := range merged.Spec.Template.Spec.Containers {
		for name, p := range map[string]*corev1.Probe{
			"livenessProbe":  c.LivenessProbe,
			"readinessProbe": c.ReadinessProbe,
			"startupProbe":   c.StartupProbe,
		} {
			if p != nil && !probeHasHandler(p) {
				return fmt.Errorf("container %q %s has no handler (rejected by K8s DaemonSet validation)", c.Name, name)
			}
		}
	}
	return nil
}

func TestVizierPemPatchAndMigrateEngines(t *testing.T) {
	// 1. Default ADAPTIVE_MIGRATE_ENGINES is "false", overridable per shoot to "true".
	defOut := renderSOCChart(t,
		"--set", "pixie.cloudAddr=withpixie.ai:443",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "credentials.pixieApiKey=dummy-api-key",
	)
	if !strings.Contains(defOut, "- name: ADAPTIVE_MIGRATE_ENGINES\n          value: \"false\"") {
		t.Fatalf("expected default ADAPTIVE_MIGRATE_ENGINES=\"false\"")
	}
	if !strings.Contains(defOut, "- name: AE_DENTRY_WRITES_STANDING\n          value: \"false\"") {
		t.Fatalf("expected default AE_DENTRY_WRITES_STANDING=\"false\"")
	}
	onOut := renderSOCChart(t,
		"--set", "pixie.cloudAddr=withpixie.ai:443",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "credentials.pixieApiKey=dummy-api-key",
		"--set", "adaptiveExport.migrateEngines=true",
		"--set", "adaptiveExport.dentryWritesStanding=true",
	)
	if !strings.Contains(onOut, "- name: ADAPTIVE_MIGRATE_ENGINES\n          value: \"true\"") {
		t.Fatalf("expected adaptiveExport.migrateEngines=true to render ADAPTIVE_MIGRATE_ENGINES=\"true\"")
	}
	if !strings.Contains(onOut, "- name: AE_DENTRY_WRITES_STANDING\n          value: \"true\"") {
		t.Fatalf("expected adaptiveExport.dentryWritesStanding=true to render AE_DENTRY_WRITES_STANDING=\"true\"")
	}

	// 2. Extract vizier-pem strategic merge patch from rendered Vizier CR and prove:
	//    (a) old handler-less livenessProbe patch fails K8s probe handler validation, and
	//    (b) current rendered vizier-pem patch succeeds with valid handlers on all probes.
	oldBrokenPatch := `{"spec":{"template":{"spec":{"containers":[{"name":"pem","livenessProbe":{"timeoutSeconds":10,"periodSeconds":20,"failureThreshold":5}}]}}}}`
	if err := applyPemPatchAndValidateProbes(oldBrokenPatch); err == nil {
		t.Fatalf("expected old handler-less livenessProbe patch to fail validation")
	}

	var pemPatch string
	for _, doc := range strings.Split(defOut, "\n---") {
		var obj struct {
			Kind string `json:"kind"`
			Spec struct {
				Patches map[string]string `json:"patches"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(doc), &obj); err == nil && obj.Kind == "Vizier" {
			pemPatch = obj.Spec.Patches["vizier-pem"]
			break
		}
	}
	if pemPatch == "" {
		t.Fatalf("did not find Vizier spec.patches.vizier-pem in rendered output")
	}
	if err := applyPemPatchAndValidateProbes(pemPatch); err != nil {
		t.Fatalf("rendered vizier-pem patch failed K8s probe validation: %v", err)
	}
}

func extractRBACRules(t *testing.T, manifest, kind, name string) []rbacv1.PolicyRule {
	t.Helper()
	for _, doc := range strings.Split(manifest, "\n---") {
		var meta struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Rules []rbacv1.PolicyRule `json:"rules"`
		}
		if err := yaml.Unmarshal([]byte(doc), &meta); err != nil {
			continue
		}
		if meta.Kind == kind && meta.Metadata.Name == name {
			return meta.Rules
		}
	}
	t.Fatalf("did not find %s/%s in rendered manifest", kind, name)
	return nil
}

func TestBobAutoSBoBRBACMatchesBobDaemonChart(t *testing.T) {
	if testing.Short() || os.Getenv("SOC_OFFLINE_TESTS") == "1" {
		t.Skip("skipping upstream bob-daemon chart comparison in short/offline mode")
	}
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}

	chartVersion := "1.41.0-duckling293-bastion-rc1"

	tmpDir := t.TempDir()
	pullOut, err := exec.Command(
		"helm", "pull",
		"--repo", "https://k8sstormcenter.github.io/helm-charts",
		"bob-daemon",
		"--version", chartVersion,
		"--untar",
		"--untardir", tmpDir,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("helm pull bob-daemon %s failed: %v\n%s", chartVersion, err, string(pullOut))
	}
	bobChartDir := filepath.Join(tmpDir, "bob-daemon")

	cases := []struct {
		name      string
		socArgs   []string
		bobArgs   []string
		checkRole bool
	}{
		{
			name: "cluster-wide (empty includeNamespaces)",
			socArgs: []string{
				"--set", "pixie.mode=standalone-pem",
				"--set", "pixie.clusterName=test-shoot",
			},
			bobArgs: []string{
				"-s", "templates/node-agent/auto-sbob.yaml",
				"--set", "bobAutoSBoB.enabled=true",
			},
		},
		{
			name: "namespaced (includeNamespaces set)",
			socArgs: []string{
				"--set", "pixie.mode=standalone-pem",
				"--set", "pixie.clusterName=test-shoot",
				"--set", "bobAutoSBoB.includeNamespaces={ns-a}",
			},
			bobArgs: []string{
				"-s", "templates/node-agent/auto-sbob.yaml",
				"--set", "bobAutoSBoB.enabled=true",
				"--set", "bobAutoSBoB.includeNamespaces={ns-a}",
			},
			checkRole: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			socOut := renderSOCChart(t, tc.socArgs...)
			bobCmdArgs := append([]string{"template", "bob-daemon", bobChartDir}, tc.bobArgs...)
			bobBytes, err := exec.Command("helm", bobCmdArgs...).CombinedOutput()
			if err != nil {
				t.Fatalf("helm template bob-daemon %s failed: %v\n%s", chartVersion, err, string(bobBytes))
			}
			bobOut := string(bobBytes)

			gotCluster := extractRBACRules(t, socOut, "ClusterRole", "bob-auto-sbob-reader")
			wantCluster := extractRBACRules(t, bobOut, "ClusterRole", "bob-auto-sbob-reader")
			if !reflect.DeepEqual(gotCluster, wantCluster) {
				t.Errorf("ClusterRole/bob-auto-sbob-reader rules drift from bob-daemon %s:\ngot:  %+v\nwant: %+v", chartVersion, gotCluster, wantCluster)
			}

			if tc.checkRole {
				gotRole := extractRBACRules(t, socOut, "Role", "bob-auto-sbob-writer")
				wantRole := extractRBACRules(t, bobOut, "Role", "bob-auto-sbob-writer")
				if !reflect.DeepEqual(gotRole, wantRole) {
					t.Errorf("Role/bob-auto-sbob-writer rules drift from bob-daemon %s:\ngot:  %+v\nwant: %+v", chartVersion, gotRole, wantRole)
				}
			}
		})
	}
}

func TestKubescapeRuleAlertBindingsSplit(t *testing.T) {
	out := renderSOCChart(t,
		"-s", "templates/kubescape-rules.yaml",
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "kubescape.enabled=true",
	)

	type matchExpr struct {
		Key      string   `json:"key"`
		Operator string   `json:"operator"`
		Values   []string `json:"values"`
	}
	type binding struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Spec struct {
			NamespaceSelector struct {
				MatchExpressions []matchExpr `json:"matchExpressions"`
			} `json:"namespaceSelector"`
			PodSelector struct {
				MatchExpressions []matchExpr `json:"matchExpressions"`
			} `json:"podSelector"`
			Rules []struct {
				RuleName string `json:"ruleName"`
			} `json:"rules"`
		} `json:"spec"`
	}

	bindings := map[string]binding{}
	for _, doc := range strings.Split(out, "\n---") {
		var b binding
		if err := yaml.Unmarshal([]byte(doc), &b); err != nil {
			t.Fatalf("failed to unmarshal rendered document: %v\n%s", err, doc)
		}
		if b.Kind != "RuntimeRuleAlertBinding" {
			continue
		}
		if _, dup := bindings[b.Metadata.Name]; dup {
			t.Fatalf("duplicate RuntimeRuleAlertBinding %q", b.Metadata.Name)
		}
		bindings[b.Metadata.Name] = b
	}

	if len(bindings) != 2 {
		t.Fatalf("expected 2 RuntimeRuleAlertBinding objects, got %d (%v)", len(bindings), bindings)
	}

	allPods, ok := bindings["all-rules-all-pods"]
	if !ok {
		t.Fatalf("missing RuntimeRuleAlertBinding/all-rules-all-pods")
	}
	boundPods, ok := bindings["all-rules-bound-pods"]
	if !ok {
		t.Fatalf("missing RuntimeRuleAlertBinding/all-rules-bound-pods")
	}

	wantAllPodsSel := []matchExpr{{Key: "sbob/user-defined-profile", Operator: "DoesNotExist"}}
	if !reflect.DeepEqual(allPods.Spec.PodSelector.MatchExpressions, wantAllPodsSel) {
		t.Fatalf("all-rules-all-pods podSelector.matchExpressions = %+v, want %+v", allPods.Spec.PodSelector.MatchExpressions, wantAllPodsSel)
	}
	wantBoundPodsSel := []matchExpr{{Key: "sbob/user-defined-profile", Operator: "Exists"}}
	if !reflect.DeepEqual(boundPods.Spec.PodSelector.MatchExpressions, wantBoundPodsSel) {
		t.Fatalf("all-rules-bound-pods podSelector.matchExpressions = %+v, want %+v", boundPods.Spec.PodSelector.MatchExpressions, wantBoundPodsSel)
	}

	if !reflect.DeepEqual(allPods.Spec.NamespaceSelector, boundPods.Spec.NamespaceSelector) {
		t.Fatalf("namespaceSelector mismatch between bindings:\nall-rules-all-pods:   %+v\nall-rules-bound-pods: %+v",
			allPods.Spec.NamespaceSelector, boundPods.Spec.NamespaceSelector)
	}

	const filesAccessRule = "Files Access Anomalies in container"
	hasRule := func(b binding, name string) bool {
		for _, r := range b.Spec.Rules {
			if r.RuleName == name {
				return true
			}
		}
		return false
	}

	if len(allPods.Spec.Rules) != 29 {
		t.Fatalf("all-rules-all-pods rule count = %d, want 29", len(allPods.Spec.Rules))
	}
	if hasRule(allPods, filesAccessRule) {
		t.Fatalf("all-rules-all-pods must exclude %q", filesAccessRule)
	}
	if len(boundPods.Spec.Rules) != 30 {
		t.Fatalf("all-rules-bound-pods rule count = %d, want 30", len(boundPods.Spec.Rules))
	}
	if !hasRule(boundPods, filesAccessRule) {
		t.Fatalf("all-rules-bound-pods must include %q", filesAccessRule)
	}
}

func extractRulesTags(t *testing.T, manifest string) map[string][]string {
	t.Helper()
	for _, doc := range strings.Split(manifest, "\n---") {
		var obj struct {
			Kind string `json:"kind"`
			Spec struct {
				Rules []struct {
					ID   string   `json:"id"`
					Tags []string `json:"tags"`
				} `json:"rules"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
			continue
		}
		if obj.Kind == "Rules" {
			out := make(map[string][]string, len(obj.Spec.Rules))
			for _, r := range obj.Spec.Rules {
				out[r.ID] = r.Tags
			}
			return out
		}
	}
	t.Fatalf("did not find kind: Rules in rendered manifest")
	return nil
}

func containsString(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

func TestKubescapeHostRulesAndHostNetworkSensor(t *testing.T) {
	wantHostRules := []string{"R1000", "R1002", "R1005", "R1007", "R1008", "R1015"}

	// 1. Default render: all 6 host rules carry both context:kubernetes and context:host,
	//    R1006 does NOT carry context:host, hostMonitoringEnabled is true,
	//    and hostNetworkSensorEnabled is true because R1008 is in kubescape.hostRules.
	defOut := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
	)
	defTags := extractRulesTags(t, defOut)
	for _, id := range wantHostRules {
		tags, ok := defTags[id]
		if !ok {
			t.Fatalf("rule %s missing from rendered default-rules", id)
		}
		if !containsString(tags, "context:kubernetes") || !containsString(tags, "context:host") {
			t.Errorf("default render rule %s tags = %v, want both context:kubernetes and context:host", id, tags)
		}
	}
	if containsString(defTags["R1006"], "context:host") || containsString(defTags["R1006"], "context:kubernetes") {
		t.Errorf("default render rule R1006 should NOT have context tags, got %v", defTags["R1006"])
	}
	if !strings.Contains(defOut, `"hostMonitoringEnabled": true`) {
		t.Errorf("expected default render to set hostMonitoringEnabled: true when kubescape.hostRules is non-empty")
	}
	if !strings.Contains(defOut, `"hostNetworkSensorEnabled": true`) {
		t.Errorf("expected default render to set hostNetworkSensorEnabled: true when R1008 is in kubescape.hostRules")
	}

	// 2. Removing R1008 from kubescape.hostRules disables hostNetworkSensorEnabled
	//    and omits context:host / context:kubernetes from R1008, while keeping hostMonitoringEnabled true.
	noR1008Out := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "kubescape.hostRules={R1000,R1002,R1005,R1007,R1015}",
	)
	if !strings.Contains(noR1008Out, `"hostMonitoringEnabled": true`) {
		t.Errorf("expected hostMonitoringEnabled: true when kubescape.hostRules is non-empty")
	}
	if !strings.Contains(noR1008Out, `"hostNetworkSensorEnabled": false`) {
		t.Errorf("expected hostNetworkSensorEnabled: false when R1008 is removed from kubescape.hostRules")
	}
	noR1008Tags := extractRulesTags(t, noR1008Out)
	if containsString(noR1008Tags["R1008"], "context:host") || containsString(noR1008Tags["R1008"], "context:kubernetes") {
		t.Errorf("R1008 should not have context tags when omitted from hostRules, got %v", noR1008Tags["R1008"])
	}
	for _, id := range []string{"R1000", "R1002", "R1005", "R1007", "R1015"} {
		if !containsString(noR1008Tags[id], "context:host") || !containsString(noR1008Tags[id], "context:kubernetes") {
			t.Errorf("rule %s missing context tags when still in hostRules, got %v", id, noR1008Tags[id])
		}
	}

	// 3. Empty kubescape.hostRules omits context tags from all 6 rules and disables hostMonitoringEnabled + hostNetworkSensorEnabled.
	emptyOut := renderSOCChart(t,
		"--set", "pixie.mode=standalone-pem",
		"--set", "pixie.clusterName=test-shoot",
		"--set-json", "kubescape.hostRules=[]",
	)
	if !strings.Contains(emptyOut, `"hostMonitoringEnabled": false`) {
		t.Errorf("expected hostMonitoringEnabled: false when kubescape.hostRules is empty")
	}
	if !strings.Contains(emptyOut, `"hostNetworkSensorEnabled": false`) {
		t.Errorf("expected hostNetworkSensorEnabled: false when kubescape.hostRules is empty")
	}
	emptyTags := extractRulesTags(t, emptyOut)
	for _, id := range wantHostRules {
		if containsString(emptyTags[id], "context:host") || containsString(emptyTags[id], "context:kubernetes") {
			t.Errorf("rule %s should not have context tags when hostRules is empty, got %v", id, emptyTags[id])
		}
	}

	// 4. Unknown rule ID fails rendering.
	if _, err := exec.LookPath("helm"); err == nil {
		chartDir := filepath.Join("..", "..", "charts", "internal", "soc")
		if out, err := exec.Command("helm", "template", "soc", chartDir,
			"--set", "pixie.mode=standalone-pem",
			"--set", "pixie.clusterName=test-shoot",
			"--set", "kubescape.hostRules={R9999}",
		).CombinedOutput(); err == nil {
			t.Errorf("expected unknown rule ID in kubescape.hostRules to fail render, got:\n%s", string(out))
		} else if !strings.Contains(string(out), "kubescape.hostRules contains unknown rule ID(s): [R9999]") {
			t.Errorf("unexpected error message for unknown rule ID: %s", string(out))
		}
	}
}
