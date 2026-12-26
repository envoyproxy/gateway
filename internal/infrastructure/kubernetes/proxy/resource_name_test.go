// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package proxy

import (
	"testing"

	"k8s.io/apimachinery/pkg/util/validation"
)

func TestExpectedResourceHashedNameWithDots(t *testing.T) {
	name := ExpectedResourceHashedName("namespace/gateway.example")
	if errs := validation.IsDNS1035Label(name); len(errs) != 0 {
		t.Fatalf("invalid Service name %q: %v", name, errs)
	}
}
