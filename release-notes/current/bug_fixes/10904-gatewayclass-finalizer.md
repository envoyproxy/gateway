Fixed GatewayClass deletion getting stuck when Kubernetes garbage collection removes its foreground deletion finalizer while Envoy Gateway removes its own finalizer after the last Gateway disappears.
