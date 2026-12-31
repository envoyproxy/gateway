Added `initContainers` to `EnvoyProxy.spec.provider.kubernetes.envoyDaemonSet`, so an Envoy proxy that runs as a DaemonSet can have init containers, as one that runs as a Deployment already can.
