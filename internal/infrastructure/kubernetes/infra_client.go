// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"reflect"

	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type InfraClient struct {
	client.Client
}

func New(cli client.Client) *InfraClient {
	return &InfraClient{
		Client: cli,
	}
}

func (cli *InfraClient) ServerSideApply(ctx context.Context, obj client.Object) error {
	opts := []client.PatchOption{client.ForceOwnership, client.FieldOwner("envoy-gateway")}
	if err := cli.Patch(ctx, obj, client.Apply, opts...); err != nil {
		// Resource specs can contain credentials, so only report the object's identity.
		kind := obj.GetObjectKind().GroupVersionKind().Kind
		if kind == "" {
			kind = fmt.Sprintf("%T", obj)
		}
		return fmt.Errorf("failed to apply %s %s: %w", kind, client.ObjectKeyFromObject(obj), err)
	}

	return nil
}

// DeleteAllExcept delete all resources filter by ListOption except the one specified by key.
func (cli *InfraClient) DeleteAllExcept(ctx context.Context, objList client.ObjectList, key client.ObjectKey, listOpts ...client.ListOption) error {
	if err := cli.List(ctx, objList, listOpts...); err != nil {
		if kerrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	v := reflect.ValueOf(objList).Elem()
	items := v.FieldByName("Items")

	for i := range items.Len() {
		item := items.Index(i)
		name := item.FieldByName("Name")
		namespace := item.FieldByName("Namespace")

		if name.String() == key.Name && namespace.String() == key.Namespace {
			continue
		}

		if err := cli.Delete(ctx, item.Addr().Interface().(client.Object)); err != nil {
			return err
		}
	}

	return nil
}

func (cli *InfraClient) Delete(ctx context.Context, object client.Object) error {
	if err := cli.Client.Delete(ctx, object); err != nil {
		if kerrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return nil
}

// GetUID retrieves the uid of one resource.
func (cli *InfraClient) GetUID(ctx context.Context, key client.ObjectKey, current client.Object) (types.UID, error) {
	if err := cli.Get(ctx, key, current); err != nil {
		return "", err
	}
	return current.GetUID(), nil
}
