Not-ready pods of a Service with `publishNotReadyAddresses: true` now get traffic, as they do through kube-proxy; before, they were drained. Terminating pods still drain.
