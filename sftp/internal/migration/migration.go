// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/telekom/controlplane/common/pkg/changeset"
)

// Operation is a backend operation of the SFTP service. Delete selects how the gate records it.
type Operation struct {
	Name   string
	Delete bool
}

var (
	CreateOrUpdateUser = Operation{Name: "create-or-update-user"}
	DeleteUser         = Operation{Name: "delete-user", Delete: true}
	UpdatePublicKeys   = Operation{Name: "update-public-keys"}
	ClearPublicKeys    = Operation{Name: "clear-public-keys"}
)

// Run records an opaque intent because SFTP cannot read the current backend state.
func Run[T changeset.Object[T]](ctx context.Context, gate *changeset.Gate, obj T, kind string, operation Operation, request any, apply func(context.Context) error) error {
	if gate == nil {
		return apply(ctx)
	}

	input, err := json.Marshal(struct {
		UID        string
		Namespace  string
		Name       string
		Generation int64
		Operation  string
		Request    any
	}{string(obj.GetUID()), obj.GetNamespace(), obj.GetName(), obj.GetGeneration(), operation.Name, request})
	if err != nil {
		return fmt.Errorf("encoding SFTP operation intent: %w", err)
	}
	digest := sha256.Sum256(input)
	intent := map[string]string{"operation": operation.Name, "fingerprint": hex.EncodeToString(digest[:])}
	ref := changeset.Ref{Kind: kind, Name: obj.GetNamespace() + "/" + obj.GetName()}

	return changeset.Run(ctx, gate, obj, kind, func(ctx context.Context, _ T) error {
		var allowed bool
		var checkErr error
		if operation.Delete {
			allowed, checkErr = gate.CheckDelete(ctx, ref, intent)
		} else {
			allowed, checkErr = gate.CheckWrite(ctx, ref, intent, nil, true)
		}
		if checkErr != nil || !allowed {
			return checkErr
		}
		return apply(ctx)
	})
}
