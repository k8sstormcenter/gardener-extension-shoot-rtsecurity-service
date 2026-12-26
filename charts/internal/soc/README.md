# soc Chart

Internal Helm chart rendered into shoot clusters by `gardener-extension-shoot-rtsecurity-service`.

## Intentional `detection.mode: default` Sensor Tuning

The default `bob-daemon` configuration emitted by `templates/_helpers.tpl` (`soc.kubescape.nodeAgentConfig`) and `values.yaml` deliberately diverges from upstream `bob-daemon` production defaults in the following settings:

- Short learning and sniffing timers (`initialDelay: 15s`, `updatePeriod: 30s`, `maxSniffingTime: 10m`)
- `suggester` enabled with `scope: full`, `delta.enabled: true`, and `peers.enabled: true`

These settings are intentionally tuned for the shoot testbed and killchain scoring role (active since October), where short-lived workloads need fast live profile suggestions.
