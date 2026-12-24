// SPDX-License-Identifier: Apache-2.0

package values

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gardener/gardener/extensions/pkg/util"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/charts"
	socv1alpha1 "github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/apis/soc/v1alpha1"
	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/constants"
	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/utils"
)

func extractCRDNames(t *testing.T, manifest string) []string {
	t.Helper()
	var names []string
	for _, doc := range strings.Split(manifest, "\n---") {
		doc = strings.TrimSpace(doc)
		if doc == "" {
			continue
		}
		var obj struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		}
		if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
			continue
		}
		if obj.Kind == "CustomResourceDefinition" && obj.Metadata.Name != "" {
			names = append(names, obj.Metadata.Name)
		}
	}
	return names
}

func TestEmbeddedRendererAndCRDs(t *testing.T) {
	mode := "default"
	cloudAddr := "work.soc.k8sstormcenter.com:443"
	cfg := &socv1alpha1.SOCConfig{
		Mode: socv1alpha1.ModeSelfContained,
		Pixie: &socv1alpha1.Pixie{
			CloudAddr: &cloudAddr,
		},
		Detection: &socv1alpha1.Detection{
			Mode:                &mode,
			LearnOnlyNamespaces: []string{"kube-system", "cert-manager", "external-dns", "tailscale-system", "traefik"},
		},
	}

	apiKeySecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "ref-pixie-api-key", Namespace: "shoot--test--k3s-2"},
		Data:       map[string][]byte{"api-key": []byte("dummy-api-key")},
	}
	pullSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "ref-pull-entlein", Namespace: "shoot--test--k3s-2"},
		Type:       corev1.SecretTypeDockerConfigJson,
		Data:       map[string][]byte{corev1.DockerConfigJsonKey: []byte(`{"auths":{}}`)},
	}
	cb := NewConfigBuilder(fake.NewClientBuilder().WithObjects(apiKeySecret, pullSecret).Build())
	vals, err := cb.BuildSOCValues(context.Background(), &utils.ReconcileContext{
		Namespace:   "shoot--test--k3s-2",
		ClusterName: "k3s-2",
		SOCConfig:   cfg,
		ResourceSection: []gardencorev1beta1.NamedResourceReference{
			{Name: RefPixieAPIKey, ResourceRef: autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "pixie-api-key"}},
			{Name: RefPullEntlein, ResourceRef: autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "pull-entlein"}},
		},
	})
	if err != nil {
		t.Fatalf("BuildSOCValues failed: %v", err)
	}

	bob, _ := vals["bob-daemon"].(map[string]any)
	if bob == nil {
		t.Fatalf("expected bob-daemon values map to be populated")
	}
	if bob["clusterName"] != "k3s-2" {
		t.Errorf("bob-daemon.clusterName = %v, want k3s-2", bob["clusterName"])
	}
	if bob["imagePullSecrets"] != "duckling-pull" {
		t.Errorf("bob-daemon.imagePullSecrets = %v, want duckling-pull", bob["imagePullSecrets"])
	}
	ex, _ := bob["excludeNamespaces"].(string)
	for _, lo := range []string{"kube-system", "cert-manager", "external-dns", "tailscale-system", "traefik"} {
		for _, item := range strings.Split(ex, ",") {
			if item == lo {
				t.Errorf("bob-daemon.excludeNamespaces still contains learnOnly namespace %q: %s", lo, ex)
			}
		}
	}

	renderer, err := util.NewChartRendererForShoot("1.32.0")
	if err != nil {
		t.Fatalf("NewChartRendererForShoot failed: %v", err)
	}
	chartPath := filepath.Join(charts.InternalChartsPath, constants.SOCChartname)
	release, err := renderer.RenderEmbeddedFS(charts.InternalChart, chartPath, constants.SOCChartname, metav1.NamespaceDefault, vals)
	if err != nil {
		t.Fatalf("RenderEmbeddedFS failed: %v", err)
	}
	crdManifest, err := RenderEmbeddedChartCRDs(charts.InternalChart, chartPath, vals)
	if err != nil {
		t.Fatalf("RenderEmbeddedChartCRDs failed: %v", err)
	}

	templateCRDs := extractCRDNames(t, string(release.Manifest()))
	dirCRDs := extractCRDNames(t, string(crdManifest))
	all := append(append([]string{}, templateCRDs...), dirCRDs...)

	t.Logf("template CRDs (%d): %v", len(templateCRDs), templateCRDs)
	t.Logf("crds/ dir CRDs (%d): %v", len(dirCRDs), dirCRDs)

	if len(dirCRDs) != 4 {
		t.Errorf("expected 4 CRDs from crds/ directories (bob-daemon + bob-daemon-alert-crd), got %d: %v", len(dirCRDs), dirCRDs)
	}
	if len(all) != 20 {
		t.Errorf("expected 20 total CRDs (15 bob-daemon + 4 clickhouse + 1 pixie), got %d: %v", len(all), all)
	}
}
