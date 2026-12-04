Fixed merge backends giving a route its own cluster when a route-level BackendTrafficPolicy only set fields that its route kind ignores, such as http1 on a GRPCRoute.
