Fixed the Envoy Gateway readiness probe reporting ready as soon as the provider cache synced, before the xDS server and other runners had started.
