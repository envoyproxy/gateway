Fixed BackendTrafficPolicy accepting a local rate limit rule with `requests: 0`. Envoy rejects a zero token bucket, so the route configuration was never applied; the policy is now marked invalid.
