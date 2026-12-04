// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package host

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/types"

	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/ir"
)

// TODO: add ratelimit support for host infra

// CreateOrUpdateRateLimitInfra creates the managed host rate limit process, if it doesn't exist.
func (i *Infra) CreateOrUpdateRateLimitInfra(_ context.Context) error {
	return fmt.Errorf("create/update ratelimit infrastructure is not supported yet for host infrastructure")
}

// DeleteRateLimitInfra is a no-op for host infrastructure since rate limiting
// is not yet supported, so there is nothing to clean up.
func (i *Infra) DeleteRateLimitInfra(_ context.Context) error {
	return nil
}

// CreateOrUpdateDedicatedRateLimitInfra is a no-op: host infrastructure can't provision dedicated
// rate limit services, and the translator rejects Gateways that request one.
func (i *Infra) CreateOrUpdateDedicatedRateLimitInfra(_ context.Context, _ *ir.RateLimitInfra) error {
	return nil
}

// DeleteDedicatedRateLimitInfra is a no-op since host infrastructure never provisions dedicated
// rate limit services.
func (i *Infra) DeleteDedicatedRateLimitInfra(_ context.Context, _ types.NamespacedName, _ string) error {
	return nil
}

// ListDedicatedRateLimitInfra returns nothing since host infrastructure never provisions
// dedicated rate limit services.
func (i *Infra) ListDedicatedRateLimitInfra(_ context.Context) ([]scope.Instance, error) {
	return nil, nil
}
