// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package utils

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/validation"
)

func TestGatewayResourceName(t *testing.T) {
	generated := GatewayResourceName(strings.Repeat("a", 64))
	for _, name := range []string{"example", strings.Repeat("a", 63), strings.Repeat("a", 64), strings.Repeat("a", 253), "a.b", "123", generated} {
		result := GatewayResourceName(name)
		if errs := validation.IsDNS1035Label(result); len(errs) != 0 {
			t.Errorf("%q: invalid resource name %q: %v", name, result, errs)
		}
		if result != GatewayResourceName(name) {
			t.Errorf("%q: unstable name", name)
		}
		if name == "example" || name == strings.Repeat("a", 63) {
			if result != name {
				t.Errorf("%q: unexpected change", name)
			}
		} else if result == name {
			t.Errorf("%q: expected generated name", name)
		}
	}
	if GatewayResourceName(generated) == generated {
		t.Fatal("reserved name was not escaped")
	}
}
