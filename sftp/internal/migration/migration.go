// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
)

// Run records an opaque intent because SFTP cannot read the current backend state.
func Run[T changeset.Object[T]](ctx context.Context, gate *changeset.Gate, obj T, kind, operation string, request any, apply func(context.Context) error) error {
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
	}{string(obj.GetUID()), obj.GetNamespace(), obj.GetName(), obj.GetGeneration(), operation, request})
	if err != nil {
		return fmt.Errorf("encoding SFTP operation intent: %w", err)
	}
	digest := sha256.Sum256(input)
	intent := map[string]string{"operation": operation, "fingerprint": hex.EncodeToString(digest[:])}
	ref := changeset.Ref{Kind: kind, Name: obj.GetNamespace() + "/" + obj.GetName()}

	applying := false
	err = changeset.Run(ctx, gate, obj, kind, func(ctx context.Context, _ T) error {
		var allowed bool
		var checkErr error
		if operation == "delete-user" {
			allowed, checkErr = gate.CheckDelete(ctx, ref, intent)
		} else {
			allowed, checkErr = gate.CheckWrite(ctx, ref, intent, nil, true)
		}
		if checkErr != nil || !allowed {
			return checkErr
		}
		applying = true
		return apply(ctx)
	})
	var blocked ctrlerrors.BlockedError
	if !applying && errors.As(err, &blocked) && blocked.IsBlocked() {
		return fmt.Errorf("%w: %w", ctrlerrors.ErrMigrationApprovalRequired, err)
	}
	return err
}
