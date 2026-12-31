Fixed the HTTP dynamic forward proxy loopback deny list inspecting only the host rewrite header on
routes that take the upstream host from a header (`urlRewrite.hostname.type: Header`). Envoy rewrites
`:authority` from that header only when it is present and not empty, so a request that omits it, or
sends it empty, reaches the dynamic forward proxy with the `:authority` the client sent while the RBAC
filter evaluates a header that is not there. The deny list now also matches a loopback `:authority`
while the rewrite header carries no value. The resolved-address filter installed by
`DynamicResolverProtection`, which is enabled by default, still blocked the loopback address on that
path, so the deny list is the only guard where that runtime flag is turned off.
