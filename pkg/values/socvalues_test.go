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
	"regexp"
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
	args := append([]string{"template", "soc", chartDir, "--include-crds"}, setArgs...)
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
		"docker.io/entlein/duckling:v0.1.0-lts290-d9622423@sha256:f9b5c11e3071e41a06b2a29e894e1fc33ab438a0385ab24ce48439fce3094833",
		"value: 100000100",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("external render missing %q", want)
		}
	}
	var foundBobDaemonCM bool
	for _, doc := range strings.Split(out, "\n---") {
		var cm struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Data map[string]string `json:"data"`
		}
		if err := yaml.Unmarshal([]byte(doc), &cm); err != nil {
			continue
		}
		if cm.Kind == "ConfigMap" && cm.Metadata.Name == "bob-daemon" {
			foundBobDaemonCM = true
			var cfg struct {
				EventDedup struct {
					Enabled bool `json:"enabled"`
				} `json:"eventDedup"`
				FIM struct {
					DedupConfig struct {
						DedupEnabled bool `json:"dedupEnabled"`
					} `json:"dedupConfig"`
				} `json:"fim"`
				NestedContainersEnabled bool     `json:"nestedContainersEnabled"`
				NestedContainerRules    []string `json:"nestedContainerRules"`
			}
			raw := cm.Data["config.json"]
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				t.Fatalf("parse ConfigMap/bob-daemon config.json: %v\n%s", err, raw)
			}
			if cfg.EventDedup.Enabled {
				t.Errorf("eventDedup.enabled = true, want false")
			}
			if cfg.FIM.DedupConfig.DedupEnabled {
				t.Errorf("fim.dedupConfig.dedupEnabled = true, want false")
			}
			if cfg.NestedContainersEnabled {
				t.Errorf("nestedContainersEnabled = true, want false")
			}
			wantRules := []string{"R0010", "R1002", "R1004", "R1005", "R1006", "R1015", "R1032"}
			if !reflect.DeepEqual(cfg.NestedContainerRules, wantRules) {
				t.Errorf("nestedContainerRules = %v, want %v", cfg.NestedContainerRules, wantRules)
			}
			break
		}
	}
	if !foundBobDaemonCM {
		t.Fatalf("external render missing ConfigMap/bob-daemon")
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
		"--set", "bob-daemon.bobAutoSBoB.enabled=false",
	)
	if strings.Contains(out, "name: bob-auto-sbob") {
		t.Errorf("render with bob-daemon.bobAutoSBoB.enabled=false should omit bob-auto-sbob")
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
							Image: "ghcr.io/k8sstormcenter/vizier-pem_image:0.14.23-beta.5",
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
	// 1. Default ADAPTIVE_MIGRATE_ENGINES is "true", overridable per shoot to "false".
	defOut := renderSOCChart(t,
		"--set", "pixie.cloudAddr=withpixie.ai:443",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "credentials.pixieApiKey=dummy-api-key",
	)
	if !strings.Contains(defOut, "- name: ADAPTIVE_MIGRATE_ENGINES\n          value: \"true\"") {
		t.Fatalf("expected default ADAPTIVE_MIGRATE_ENGINES=\"true\"")
	}
	offOut := renderSOCChart(t,
		"--set", "pixie.cloudAddr=withpixie.ai:443",
		"--set", "pixie.clusterName=test-shoot",
		"--set", "credentials.pixieApiKey=dummy-api-key",
		"--set", "adaptiveExport.migrateEngines=false",
	)
	if !strings.Contains(offOut, "- name: ADAPTIVE_MIGRATE_ENGINES\n          value: \"false\"") {
		t.Fatalf("expected adaptiveExport.migrateEngines=false to render ADAPTIVE_MIGRATE_ENGINES=\"false\"")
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

	valuesBytes, err := os.ReadFile(filepath.Join("..", "..", "charts", "internal", "soc", "values.yaml"))
	if err != nil {
		t.Fatalf("read values.yaml: %v", err)
	}
	var vals struct {
		Images struct {
			NodeAgent string `json:"nodeAgent"`
		} `json:"images"`
	}
	if err := yaml.Unmarshal(valuesBytes, &vals); err != nil {
		t.Fatalf("unmarshal values.yaml: %v", err)
	}
	re := regexp.MustCompile(`lts(\d+)`)
	m := re.FindStringSubmatch(vals.Images.NodeAgent)
	if len(m) != 2 {
		t.Fatalf("could not extract lts<N> version from images.nodeAgent=%q", vals.Images.NodeAgent)
	}
	chartVersion := "1.41.0-duckling" + m[1]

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
				"--set", "bob-daemon.bobAutoSBoB.includeNamespaces={ns-a}",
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
