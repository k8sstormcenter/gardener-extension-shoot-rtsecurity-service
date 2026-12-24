// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0
package values

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/charts"
	socv1alpha1 "github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/apis/soc/v1alpha1"
	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/constants"
	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/profiles"
	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/utils"
)

// ConfigBuilder turns a reconcile context into chart values.
type ConfigBuilder struct {
	client   client.Client
	profiles *profiles.Fetcher
}

func NewConfigBuilder(client client.Client) *ConfigBuilder {
	return &ConfigBuilder{client: client, profiles: profiles.NewFetcher()}
}

// BuildSOCValues returns only the values that have to be computed per shoot. Everything
// else comes from charts/internal/soc/values.yaml: helm merges the chart's own defaults
// with what is supplied here, so this deliberately does not restate them. A value that
// appears in both places is a value with two owners.
func (c *ConfigBuilder) BuildSOCValues(ctx context.Context, reconcileCtx *utils.ReconcileContext) (map[string]any, error) {
	clusterName := reconcileCtx.ClusterName
	if clusterName == "" && reconcileCtx.Shoot != nil {
		clusterName = reconcileCtx.Shoot.Name
	}

	// Deliberately an error rather than a fallback: the pixie cloud registers a new cluster
	// for every unrecognised name, so a nameless install leaves an orphan registration
	// behind. Failing the reconcile is cheaper than cleaning that up.
	if clusterName == "" {
		return nil, fmt.Errorf("cannot derive a pixie cluster name: both ReconcileContext.ClusterName and Shoot are empty")
	}

	refs := defaultCredentialRefs
	if reconcileCtx.SOCConfig != nil && reconcileCtx.SOCConfig.Credentials != nil {
		refs = refs.override(reconcileCtx.SOCConfig.Credentials)
	}
	creds, err := c.credentialValues(ctx, reconcileCtx, refs)
	if err != nil {
		return nil, err
	}

	values := map[string]any{}
	if reconcileCtx.SOCConfig != nil {
		values = reconcileCtx.SOCConfig.Values()
	}
	if err := c.addProfiles(ctx, reconcileCtx, values); err != nil {
		return nil, err
	}
	pixie, _ := values["pixie"].(map[string]any)
	if pixie == nil {
		pixie = map[string]any{}
	}
	pixie["clusterName"] = clusterName
	values["pixie"] = pixie
	values["credentials"] = creds
	if err := applyBobDaemonValues(values, clusterName, creds); err != nil {
		return nil, err
	}
	return values, nil
}

type socChartDefaults struct {
	Namespaces struct {
		Honey string `json:"honey"`
	} `json:"namespaces"`
	Kubescape struct {
		ExcludeNamespaces []string `json:"excludeNamespaces"`
	} `json:"kubescape"`
}

func loadSOCChartDefaults() (socChartDefaults, error) {
	var defs socChartDefaults
	p := filepath.Join(charts.InternalChartsPath, constants.SOCChartname, "values.yaml")
	data, err := charts.InternalChart.ReadFile(p)
	if err != nil {
		return defs, fmt.Errorf("read embedded %s: %w", p, err)
	}
	if err := yaml.Unmarshal(data, &defs); err != nil {
		return defs, fmt.Errorf("unmarshal embedded %s: %w", p, err)
	}
	return defs, nil
}

func applyBobDaemonValues(values map[string]any, clusterName string, creds map[string]any) error {
	defs, err := loadSOCChartDefaults()
	if err != nil {
		return err
	}

	bob, _ := values["bob-daemon"].(map[string]any)
	if bob == nil {
		bob = map[string]any{}
	}
	bob["clusterName"] = clusterName

	ns := defs.Namespaces.Honey
	if nsMap, ok := values["namespaces"].(map[string]any); ok {
		if honey, ok := nsMap["honey"].(string); ok && honey != "" {
			ns = honey
		}
	}
	if ns != "" {
		bob["namespace"] = ns
	}

	if pull, ok := creds["ducklingPullSecret"].(string); ok && pull != "" {
		bob["imagePullSecrets"] = "duckling-pull"
	}

	ks, _ := values["kubescape"].(map[string]any)
	if ks != nil {
		if sc, ok := ks["storageClassName"].(string); ok {
			p, _ := bob["persistence"].(map[string]any)
			if p == nil {
				p = map[string]any{}
			}
			if sc == "" {
				p["storageClass"] = "-"
			} else {
				p["storageClass"] = sc
			}
			bob["persistence"] = p
		}

		// Compute effective excludeNamespaces by subtracting learnOnlyNamespaces
		// from either the override or the chart default list.
		exclude := defs.Kubescape.ExcludeNamespaces
		if rawEx, ok := ks["excludeNamespaces"].([]string); ok {
			exclude = rawEx
		} else if rawExAny, ok := ks["excludeNamespaces"].([]any); ok {
			exclude = toStringSlice(rawExAny)
		}
		var learnOnly []string
		if rawLO, ok := ks["learnOnlyNamespaces"].([]string); ok {
			learnOnly = rawLO
		} else if rawLOAny, ok := ks["learnOnlyNamespaces"].([]any); ok {
			learnOnly = toStringSlice(rawLOAny)
		}
		if len(learnOnly) > 0 || ks["excludeNamespaces"] != nil {
			loSet := make(map[string]struct{}, len(learnOnly))
			for _, n := range learnOnly {
				loSet[n] = struct{}{}
			}
			seen := make(map[string]struct{}, len(exclude))
			out := make([]string, 0, len(exclude))
			for _, n := range exclude {
				if _, skip := loSet[n]; skip {
					continue
				}
				if _, dup := seen[n]; dup {
					continue
				}
				seen[n] = struct{}{}
				out = append(out, n)
			}
			bob["excludeNamespaces"] = strings.Join(out, ",")
		}
	}

	if autoMap, ok := values["bobAutoSBoB"].(map[string]any); ok {
		if enabled, ok := autoMap["enabled"].(bool); ok {
			ba, _ := bob["bobAutoSBoB"].(map[string]any)
			if ba == nil {
				ba = map[string]any{}
			}
			ba["enabled"] = enabled
			bob["bobAutoSBoB"] = ba
		}
	}

	if imgs, ok := values["images"].(map[string]any); ok {
		setImg := func(target []string, ref string) {
			repo, tag, digest := parseImageRef(ref)
			if repo == "" {
				return
			}
			cur := bob
			for _, k := range target {
				next, _ := cur[k].(map[string]any)
				if next == nil {
					next = map[string]any{}
					cur[k] = next
				}
				cur = next
			}
			cur["repository"] = repo
			if tag != "" {
				cur["tag"] = tag
			}
			cur["digest"] = digest
		}
		if ref, ok := imgs["nodeAgent"].(string); ok && ref != "" {
			setImg([]string{"nodeAgent", "image"}, ref)
			setImg([]string{"bobAutoSBoB", "image"}, ref)
		}
		if ref, ok := imgs["kubescapeStorage"].(string); ok && ref != "" {
			setImg([]string{"storage", "image"}, ref)
		}
		if ref, ok := imgs["kubescapeOperator"].(string); ok && ref != "" {
			setImg([]string{"operator", "image"}, ref)
		}
		if ref, ok := imgs["certgenKubectl"].(string); ok && ref != "" {
			setImg([]string{"certificates", "certgen", "image"}, ref)
		}
	}

	values["bob-daemon"] = bob
	return nil
}

func toStringSlice(in []any) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func parseImageRef(ref string) (repo, tag, digest string) {
	main := ref
	if i := strings.IndexByte(ref, '@'); i >= 0 {
		main = ref[:i]
		digest = ref[i+1:]
	}
	lastColon := strings.LastIndexByte(main, ':')
	lastSlash := strings.LastIndexByte(main, '/')
	if lastColon > lastSlash {
		repo = main[:lastColon]
		tag = main[lastColon+1:]
	} else {
		repo = main
	}
	return repo, tag, digest
}

type credentialRefs struct {
	deployKey, apiKey, pullEntlein, pullTanzeee, arcToken string
}

var defaultCredentialRefs = credentialRefs{RefPixieDeployKey, RefPixieAPIKey, RefPullEntlein, RefPullTanzeee, RefArcGithubToken}

func (r credentialRefs) override(c *socv1alpha1.Credentials) credentialRefs {
	pick := func(cur string, v *string) string {
		if v != nil && *v != "" {
			return *v
		}
		return cur
	}
	return credentialRefs{pick(r.deployKey, c.PixieDeployKey), pick(r.apiKey, c.PixieAPIKey), pick(r.pullEntlein, c.PullEntlein), pick(r.pullTanzeee, c.PullTanzeee), pick(r.arcToken, c.ArcGithubToken)}
}

// addProfiles fetches the signed-off profiles and rules and puts them in the values as
// whole documents. They are rendered verbatim: a profile is evidence that was reviewed in
// a pull request, and templating it here would mean the thing running in the shoot is not
// the thing that was signed off.
func (c *ConfigBuilder) addProfiles(ctx context.Context, reconcileCtx *utils.ReconcileContext, values map[string]any) error {
	if reconcileCtx.SOCConfig == nil || reconcileCtx.SOCConfig.Profiles == nil {
		return nil
	}
	p := reconcileCtx.SOCConfig.Profiles

	var token string
	if p.TokenRef != nil && *p.TokenRef != "" {
		s, err := c.referencedSecret(ctx, reconcileCtx, *p.TokenRef)
		if err != nil {
			return err
		}
		if s == nil {
			return fmt.Errorf("profiles.tokenRef %q is not declared in the Shoot's spec.resources", *p.TokenRef)
		}
		for _, v := range s.Data {
			token = string(v)
			break
		}
	}

	res, err := c.profiles.Fetch(ctx, profiles.Source{Repo: p.Repo, Ref: p.Ref, Path: p.Path, SuitePath: p.SuitePath, RulesPath: p.RulesPath, Token: token})
	if err != nil {
		return err
	}
	out := make([]any, 0, len(res.Documents))
	for _, d := range res.Documents {
		out = append(out, map[string]any{"name": d.Name, "content": d.Content})
	}
	values["profiles"] = map[string]any{"enabled": true, "documents": out}
	// Merged rather than assigned: these sections may already carry values from the
	// providerConfig, and a key with two owners is the bug this comment exists to prevent.
	merge := func(section, key, content string) {
		if content == "" {
			return
		}
		m, _ := values[section].(map[string]any)
		if m == nil {
			m = map[string]any{}
		}
		m[key] = content
		values[section] = m
	}
	merge("dx", "proofSuite", res.Suite)
	merge("kubescape", "rulesDocument", res.Rules)
	return nil
}

// Referenced-resource names a Shoot must use in spec.resources[] to hand this extension its
// credentials. Fixed by convention until the SOC providerConfig type exists; gardener copies
// each referenced Secret into the shoot namespace as "ref-<secret name>", which is where
// the actuator reads them. Every ref is optional: a missing one renders the stack without
// that credential rather than failing, because a cluster using a public mirror is valid.
const (
	RefPixieDeployKey = "soc-pixie-deploy-key"
	RefPixieAPIKey    = "soc-pixie-api-key"
	RefPullEntlein    = "soc-pull-entlein"
	RefPullTanzeee    = "soc-pull-tanzeee"
	RefArcGithubToken = "soc-arc-github-token"
)

// referencedSecret resolves one NamedResourceReference to the Secret gardener mirrored into
// the shoot namespace. nil, nil when the Shoot did not declare the ref.
func (c *ConfigBuilder) referencedSecret(ctx context.Context, reconcileCtx *utils.ReconcileContext, refName string) (*corev1.Secret, error) {
	for _, ref := range reconcileCtx.ResourceSection {
		if ref.Name != refName || ref.ResourceRef.Kind != "Secret" || ref.ResourceRef.APIVersion != "v1" {
			continue
		}
		s := &corev1.Secret{}
		if err := c.client.Get(ctx, client.ObjectKey{Namespace: reconcileCtx.Namespace, Name: "ref-" + ref.ResourceRef.Name}, s); err != nil {
			return nil, fmt.Errorf("resource %q is declared but ref-%s is not readable in %s: %w", refName, ref.ResourceRef.Name, reconcileCtx.Namespace, err)
		}
		return s, nil
	}
	return nil, nil
}

// credentialValues fills values.credentials from the referenced Secrets. Pull secrets are
// passed as the raw .dockerconfigjson so the chart writes kubernetes.io/dockerconfigjson
// Secrets unchanged; the deploy key is the single data value whatever its key is called.
func (c *ConfigBuilder) credentialValues(ctx context.Context, reconcileCtx *utils.ReconcileContext, refs credentialRefs) (map[string]any, error) {
	out := map[string]any{}
	for ref, key := range map[string]string{refs.pullEntlein: "ducklingPullSecret", refs.pullTanzeee: "tanzeeePullSecret"} {
		s, err := c.referencedSecret(ctx, reconcileCtx, ref)
		if err != nil {
			return nil, err
		}
		if s == nil {
			continue
		}
		cfg, ok := s.Data[corev1.DockerConfigJsonKey]
		if !ok {
			return nil, fmt.Errorf("resource %q must be a kubernetes.io/dockerconfigjson secret (missing %s)", ref, corev1.DockerConfigJsonKey)
		}
		out[key] = string(cfg)
	}
	for ref, key := range map[string]string{refs.deployKey: "pixieDeployKey", refs.apiKey: "pixieApiKey", refs.arcToken: "arcGithubToken"} {
		s, err := c.referencedSecret(ctx, reconcileCtx, ref)
		if err != nil {
			return nil, err
		}
		if s == nil {
			continue
		}
		for _, v := range s.Data {
			out[key] = string(v)
			break
		}
	}
	return out, nil
}
