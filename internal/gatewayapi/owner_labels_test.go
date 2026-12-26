// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/validation"
)

func TestGatewayOwnerLabelsLongNames(t *testing.T) {
	prefix := strings.Repeat("a", 63)
	short := GatewayOwnerLabels("ns", prefix)[OwningGatewayNameLabel]
	if short != prefix {
		t.Fatalf("short name changed: %q", short)
	}
	first := GatewayOwnerLabels("ns", prefix+"a")[OwningGatewayNameLabel]
	second := GatewayOwnerLabels("ns", prefix+"b")[OwningGatewayNameLabel]
	if first == second || first != GatewayNameLabelValue(prefix+"a") {
		t.Fatal("long names must have distinct, deterministic labels")
	}
	if errs := validation.IsValidLabelValue(first); len(errs) != 0 {
		t.Fatalf("invalid label: %v", errs)
	}
}
