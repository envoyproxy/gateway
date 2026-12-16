Fixed the SNI dynamic forward proxy loopback deny list not covering names beneath `.localhost`, which
RFC 6761 reserves for loopback alongside `localhost` itself. The HTTP dynamic forward proxy deny list
already matched them and the SNI regex is documented as mirroring it, so an SNI of `probe.localhost`
passed the network RBAC filter while the same name presented as an HTTP host was denied. The
resolved-address filter installed by `DynamicResolverProtection`, which is enabled by default, still
blocked the loopback address on that path, so the regex was the only guard where that runtime flag is
turned off.
