// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cert

import (
	"runtime"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

// CanonicalCertPath is the Debian/Ubuntu CA path used as a canonical value in golden files.
// The envoy-proxy image uses Debian, so this matches the runtime path.
const CanonicalCertPath = "/etc/ssl/certs/ca-certificates.crt"

// SystemCertPath is the location of the system trust store that Envoy reads. It starts at
// DefaultSystemCertPath and is set from the EnvoyGateway configuration before the runners start; see
// SystemCertPathFor.
var SystemCertPath = DefaultSystemCertPath()

// DefaultSystemCertPath returns the default location of the system trust store.
//
// This assumes the Envoy running in a very specific environment. For example, the default location of the system
// trust store on Debian derivatives like the envoy-proxy image being used by the infrastructure controller.
// With the Host infrastructure provider, Envoy runs on the host instead, so the location can be configured
// with systemCACertificatesPath.
func DefaultSystemCertPath() string {
	switch runtime.GOOS {
	case "darwin":
		// TODO: maybe automatically get the keychain cert? That might be macOS version dependent.
		// For now, we'll just use the root cert installed by Homebrew: brew install ca-certificates.
		//
		// See:
		// * https://apple.stackexchange.com/questions/226375/where-are-the-root-cas-stored-on-os-x
		// * https://superuser.com/questions/992167/where-are-digital-certificates-physically-stored-on-a-mac-os-x-machine
		return "/opt/homebrew/etc/ca-certificates/cert.pem"
	default:
		return CanonicalCertPath
	}
}

// SystemCertPathFor returns the system trust store location for the given EnvoyGateway configuration:
// the Host infrastructure provider's systemCACertificatesPath if set, DefaultSystemCertPath otherwise.
func SystemCertPathFor(eg *egv1a1.EnvoyGateway) string {
	if eg != nil && eg.Provider != nil && eg.Provider.Custom != nil && eg.Provider.Custom.Infrastructure != nil &&
		eg.Provider.Custom.Infrastructure.Host != nil && eg.Provider.Custom.Infrastructure.Host.SystemCACertificatesPath != nil {
		return *eg.Provider.Custom.Infrastructure.Host.SystemCACertificatesPath
	}
	return DefaultSystemCertPath()
}
