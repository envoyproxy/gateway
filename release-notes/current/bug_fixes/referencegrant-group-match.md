Fixed a cross-namespace reference being rejected even though a ReferenceGrant permits it, when another ReferenceGrant in the
target namespace matches the reference by kind but not by API group.
