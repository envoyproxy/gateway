// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package utils

import (
	"crypto/sha256"
	"fmt"
	"hash/fnv"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type NamespacedNameWithGroupKind struct {
	types.NamespacedName
	schema.GroupKind
}

// GetNamespacedNameWithGroupKind creates and returns object's NamespacedNameWithGroupKind.
func GetNamespacedNameWithGroupKind(obj client.Object) NamespacedNameWithGroupKind {
	return NamespacedNameWithGroupKind{
		NamespacedName: types.NamespacedName{
			Namespace: obj.GetNamespace(),
			Name:      obj.GetName(),
		},
		GroupKind: schema.GroupKind{
			Group: obj.GetObjectKind().GroupVersionKind().GroupKind().Group,
			Kind:  obj.GetObjectKind().GroupVersionKind().GroupKind().Kind,
		},
	}
}

// NamespacedName creates and returns object's NamespacedName.
func NamespacedName(obj client.Object) types.NamespacedName {
	return types.NamespacedName{
		Namespace: obj.GetNamespace(),
		Name:      obj.GetName(),
	}
}

// GatewayResourceName keeps names usable as pod labels and Service names.
// Reserve the generated format so a literal Gateway name cannot collide with
// another Gateway's generated resource name.
func GatewayResourceName(name string) string {
	generated := len(name) == len("gateway-")+48 && strings.HasPrefix(name, "gateway-")
	if generated {
		for _, c := range name[len("gateway-"):] {
			if !strings.ContainsRune("0123456789abcdef", c) {
				generated = false
				break
			}
		}
	}
	if len(name) > 0 && len(name) <= 63 && name[0] >= 'a' && name[0] <= 'z' && !strings.Contains(name, ".") && !generated {
		return name
	}
	return "gateway-" + Digest256(name)[:48]
}

// GetHashedName returns a partially hashed name for the string including up to the given length of the original name characters before the hash.
// Input `nsName` should be formatted as `{Namespace}/{ResourceName}`.
func GetHashedName(nsName string, length int) string {
	hashedName := Digest256(nsName)
	// replace `/` with `-` to create a valid K8s resource name
	resourceName := strings.ReplaceAll(nsName, "/", "-")
	if length > 0 && len(resourceName) > length {
		// resource name needs to be trimmed, as container port name must not contain consecutive hyphens
		trimmedName := strings.TrimSuffix(resourceName[0:length], "-")
		return fmt.Sprintf("%s-%s", trimmedName, hashedName[0:8])
	}
	// Ideally we should use 32-bit hash instead of 64-bit hash and return the first 8 characters of the hash.
	// However, we are using 64-bit hash to maintain backward compatibility.
	return fmt.Sprintf("%s-%s", resourceName, hashedName[0:8])
}

// Digest256 returns a sha256 hash of the input string.
// The hash is represented as a hexadecimal string of length 64.
func Digest256(str string) string {
	h := sha256.New() // Using sha256 instead of sha1 due to Blocklisted import crypto/sha1: weak cryptographic primitive (gosec)
	h.Write([]byte(str))
	return strings.ToLower(fmt.Sprintf("%x", h.Sum(nil)))
}

// Digest32 returns a 32-bit hash of the input string.
// The hash is represented as a hexadecimal string of length 8.
func Digest32(str string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(str))
	return fmt.Sprintf("%x", h.Sum32())
}
