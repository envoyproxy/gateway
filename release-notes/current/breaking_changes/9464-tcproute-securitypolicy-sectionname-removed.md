Attaching a SecurityPolicy to a TCPRoute rule via `sectionName` is no longer supported. This was
previously semantically incorrect but technically possible; it is now rejected at admission by CEL
validation. To apply a SecurityPolicy to a TCPRoute, target the TCPRoute itself without `sectionName`.
