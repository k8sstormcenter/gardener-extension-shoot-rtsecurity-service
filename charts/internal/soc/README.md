# soc Chart

Internal Helm chart rendered into shoot clusters by `gardener-extension-shoot-rtsecurity-service`.

## Intentional `detection.mode: default` Sensor Tuning

The default `bob-daemon` configuration emitted by `templates/_helpers.tpl` (`soc.kubescape.nodeAgentConfig`) and `values.yaml` deliberately diverges from upstream `bob-daemon` production defaults in the following settings:

- `alertDeduplication.bypass: true`
- `ruleCooldown` disabled (`ruleCooldownDuration: "0h"`, `ruleCooldownAfterCount: 1e+09`, `ruleCooldownOnProfileFailure: false`)
- Short learning and sniffing timers (`initialDelay: 15s`, `updatePeriod: 30s`, `maxSniffingTime: 10m`)
- `suggester` enabled with `scope: full`, `delta.enabled: true`, and `peers.enabled: true`

These settings are intentionally tuned for the shoot testbed and killchain scoring role (active since October), where every alert emission must be preserved without cooldown suppression or deduplication and short-lived workloads need fast live profile suggestions.
