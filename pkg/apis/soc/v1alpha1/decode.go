// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"encoding/json"
	"fmt"

	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"
)

// Decode parses an Extension's providerConfig. Unknown fields are rejected so a typo in a
// Shoot fails the reconcile instead of being silently ignored.
func Decode(raw []byte) (*SOCConfig, error) {
	cfg := &SOCConfig{}
	if err := yaml.UnmarshalStrict(raw, cfg); err != nil {
		return nil, fmt.Errorf("providerConfig is not a valid %s: %w", Kind, err)
	}
	if cfg.APIVersion != GroupVersion || cfg.Kind != Kind {
		return nil, fmt.Errorf("providerConfig must be %s %s, got %q %q", GroupVersion, Kind, cfg.APIVersion, cfg.Kind)
	}
	switch cfg.Mode {
	case "", ModeSelfContained, ModeFull:
	default:
		return nil, fmt.Errorf("providerConfig mode %q: want %s or %s", cfg.Mode, ModeSelfContained, ModeFull)
	}
	if cfg.Mode == ModeFull && (cfg.ClickHouse == nil || cfg.ClickHouse.CentralHost == nil) {
		return nil, fmt.Errorf("mode %s needs clickhouse.centralHost", ModeFull)
	}
	if cfg.ClickHouse != nil {
		if cfg.ClickHouse.AlertRetentionDays != nil && *cfg.ClickHouse.AlertRetentionDays <= 0 {
			return nil, fmt.Errorf("clickhouse.alertRetentionDays must be > 0, got %d", *cfg.ClickHouse.AlertRetentionDays)
		}
		if cfg.ClickHouse.MemoryLimit != nil {
			if _, err := resource.ParseQuantity(*cfg.ClickHouse.MemoryLimit); err != nil {
				return nil, fmt.Errorf("clickhouse.memoryLimit %q is not a valid quantity: %w", *cfg.ClickHouse.MemoryLimit, err)
			}
		}
	}
	if cfg.Pixie != nil && cfg.Pixie.Mode != nil {
		switch *cfg.Pixie.Mode {
		case "external", "standalone-pem":
		default:
			return nil, fmt.Errorf("pixie.mode %q: want external or standalone-pem", *cfg.Pixie.Mode)
		}
	}
	if cfg.Detection != nil && cfg.Detection.Mode != nil {
		switch *cfg.Detection.Mode {
		case "default", "alert", "enforce":
		default:
			return nil, fmt.Errorf("detection.mode %q: want default, alert or enforce", *cfg.Detection.Mode)
		}
	}
	if cfg.WipeState != nil && cfg.WipeState.Generation != nil && *cfg.WipeState.Generation != "" {
		if cfg.WipeState.Recorded == nil || !*cfg.WipeState.Recorded {
			return nil, fmt.Errorf("wipeState.generation requires wipeState.recorded=true")
		}
	}
	return cfg, nil
}

// Values renders the overrides as chart values; nil fields produce no key.
func (c *SOCConfig) Values() map[string]any {
	out := map[string]any{}
	set := func(section, key string, v any) {
		m, ok := out[section].(map[string]any)
		if !ok {
			m = map[string]any{}
			out[section] = m
		}
		m[key] = v
	}
	switch c.Mode {
	case ModeFull:
		set("clickhouse", "mode", "central")
	case ModeSelfContained:
		set("clickhouse", "mode", "local")
	}
	if p := c.Pixie; p != nil {
		for k, v := range map[string]*string{"mode": p.Mode, "cloudAddr": p.CloudAddr, "vizierVersion": p.VizierVersion, "dataAccess": p.DataAccess, "pemMemoryLimit": p.PemMemoryLimit, "pemMemoryRequest": p.PemMemoryRequest} {
			if v != nil {
				set("pixie", k, *v)
			}
		}
		if sp := p.StandalonePem; sp != nil {
			m := map[string]any{}
			if sp.TableStoreLimitMB != nil {
				m["tableStoreLimitMB"] = *sp.TableStoreLimitMB
			}
			if sp.BpfLoopLimit != nil {
				m["bpfLoopLimit"] = *sp.BpfLoopLimit
			}
			if sp.EnableTLSTracing != nil {
				m["enableTLSTracing"] = *sp.EnableTLSTracing
			}
			if len(m) > 0 {
				set("pixie", "standalonePem", m)
			}
		}
	}
	if ch := c.ClickHouse; ch != nil {
		if ch.RetentionHours != nil {
			set("clickhouse", "retentionHours", *ch.RetentionHours)
		}
		if ch.AlertRetentionDays != nil {
			set("clickhouse", "alertRetentionDays", *ch.AlertRetentionDays)
		}
		if ch.MemoryLimit != nil {
			set("clickhouse", "resources", map[string]any{
				"limits": map[string]any{
					"memory": *ch.MemoryLimit,
				},
			})
		}
		if ch.Storage != nil {
			set("clickhouse", "storage", *ch.Storage)
		}
		if ch.CentralHost != nil {
			set("clickhouse", "central", map[string]any{"host": *ch.CentralHost})
		}
	}
	if d := c.Detection; d != nil {
		if d.Mode != nil {
			set("kubescape", "mode", *d.Mode)
		}
		if d.Rules != nil {
			set("kubescape", "rules", d.Rules)
		}
		if d.ExcludeNamespaces != nil {
			set("kubescape", "excludeNamespaces", d.ExcludeNamespaces)
		}
		if d.LearnOnlyNamespaces != nil {
			set("kubescape", "learnOnlyNamespaces", d.LearnOnlyNamespaces)
		}
	}
	if t := c.Target; t != nil {
		if t.Enabled != nil {
			set("target", "enabled", *t.Enabled)
		}
		for k, v := range map[string]*string{"namespace": t.Namespace, "profileName": t.ProfileName, "scaleSetName": t.ScaleSetName} {
			if v != nil {
				set("target", k, *v)
			}
		}
		// Declared under target because it overrides target.scaleSetName, but it is dx that
		// scores on it, so it lands in the dx section of the values.
		if t.PodPrefix != nil {
			set("dx", "podPrefix", *t.PodPrefix)
		}
		// Replaced rather than merged, and an explicitly empty list is honoured: the delivery
		// for this workload ships no init-container profiles, and naming one that is not
		// delivered has to stay a render failure rather than become a cluster failure.
		if t.Containers != nil {
			set("target", "containers", t.Containers)
		}
		if t.InitContainers != nil {
			set("target", "initContainers", t.InitContainers)
		}
	}
	if co := c.Components; co != nil {
		for k, v := range map[string]*bool{"kubescape": co.Kubescape, "adaptiveExport": co.AdaptiveExport, "dx": co.Dx, "bobAutoSBoB": co.BobAutoSBoB} {
			if v != nil {
				set(k, "enabled", *v)
			}
		}
	}
	if ae := c.AdaptiveExport; ae != nil {
		if ae.MigrateEngines != nil {
			set("adaptiveExport", "migrateEngines", *ae.MigrateEngines)
		}
		if ae.DentryWritesStanding != nil {
			set("adaptiveExport", "dentryWritesStanding", *ae.DentryWritesStanding)
		}
	}
	if dx := c.Dx; dx != nil {
		if len(dx.ExtraEnv) > 0 {
			set("dx", "extraEnv", dx.ExtraEnv)
		}
	}
	if c.Tolerations != nil {
		set("aedx", "tolerations", c.Tolerations)
	}
	if w := c.WipeState; w != nil {
		if w.Generation != nil {
			set("wipeState", "generation", *w.Generation)
		}
		if w.MaxDatabaseGiB != nil {
			set("wipeState", "maxDatabaseGiB", *w.MaxDatabaseGiB)
		}
		for k, v := range map[string]*bool{"recorded": w.Recorded, "forensicDb": w.ForensicDB, "pixieMetadata": w.PixieMetadata, "learnedProfiles": w.LearnedProfiles} {
			if v != nil {
				set("wipeState", k, *v)
			}
		}
	}
	// Profiles are not copied here: BuildSOCValues has to fetch them, and a half-populated
	// profiles section in the values would be indistinguishable from a fetch that failed.
	if len(c.Images) > 0 {
		imgs := map[string]any{}
		for k, v := range c.Images {
			imgs[k] = v
		}
		out["images"] = imgs
	}
	return out
}

// ToJSON exists for tests and logging.
func (c *SOCConfig) ToJSON() string {
	b, _ := json.Marshal(c)
	return string(b)
}
