Fixed `egctl x translate` ignoring EnvoyProxy `mergeGateways`, which could incorrectly accept ClientTrafficPolicy configurations targeting conflicting HTTP listeners on the same port.
