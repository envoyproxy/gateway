Fixed an EndpointSlice not being reconciled when its `kubernetes.io/service-name` or
`multicluster.kubernetes.io/service-name` label was removed or changed to a backend that isn't referenced, so Envoy kept
sending traffic to the detached endpoints until an unrelated change triggered a reconcile.
