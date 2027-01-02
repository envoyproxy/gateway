Fixed Envoy Gateway reporting a successful startup before its Kubernetes watches had synced, which could hide missing RBAC permissions during an upgrade.
