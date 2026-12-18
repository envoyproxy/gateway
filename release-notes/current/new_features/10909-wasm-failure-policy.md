Added support for configuring the Wasm failure policy of an EnvoyExtensionPolicy with `wasm[].failurePolicy` (`FailClosed`, `FailOpen` or `FailReload`). `FailReload` reloads the Wasm VM after a runtime error in the module, with an optional jittered exponential backoff configured through `wasm[].reload.backoff`.

Notes:

- The `failOpen` field is superseded by `failurePolicy`; `failOpen: true` cannot be combined with `failurePolicy` and keeps mapping to `FailOpen`.
- `FailReload` and `FailOpen` through `failurePolicy` require Envoy 1.33.0 or later; on older Envoy images the `failure_policy` field is ignored and the default `FailClosed` behavior applies.
- The `xdsIR` output of `egctl translate` now reports `wasm[].failurePolicy` (`FailClosed`, `FailOpen` or `FailReload`) instead of the boolean `wasm[].failOpen`.
