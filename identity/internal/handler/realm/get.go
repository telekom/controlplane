// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package realm

import (
	"context"
	"fmt"

	"github.com/pkg/errors"

	"github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	common "github.com/telekom/controlplane/common/pkg/types"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
	secrets "github.com/telekom/controlplane/secret-manager/api"
)

func GetRealmByName(ctx context.Context, realmRef *common.ObjectRef, requireReady bool) (bool, *identityv1.Realm, error) {
	if realmRef == nil {
		return false, nil, ctrlerrors.BlockedErrorf("missing realm reference")
	}
	clientFromContext := client.ClientFromContextOrDie(ctx)

	realm := &identityv1.Realm{}
	err := clientFromContext.Get(ctx, realmRef.K8s(), realm)
	if err != nil {
		return false, nil, errors.Wrapf(err, "failed to get realm %s", realmRef.String())
	}

	ready := condition.EnsureReady(realm) == nil
	if !ready && requireReady {
		return false, nil, ctrlerrors.BlockedErrorf("realm %q is not ready", realmRef.String())
	}
	if !requireReady {
		if err = keycloak.ValidateFrontendUrl(realm.Status.AdminUrl); err != nil {
			return false, nil, ctrlerrors.BlockedErrorf("Realm %q has an invalid admin URL: %s", realmRef.String(), err)
		}
		if err = keycloak.ValidateFrontendUrl(realm.Status.AdminTokenUrl); err != nil {
			return false, nil, ctrlerrors.BlockedErrorf("Realm %q has an invalid token URL: %s", realmRef.String(), err)
		}
	}

	if realm.Status.AdminPassword != "" {
		realm.Status.AdminPassword, err = secrets.Get(ctx, realm.Status.AdminPassword)
		if err != nil {
			return false, nil, errors.Wrap(err, "failed to retrieve password from secret manager")
		}

	}

	if !requireReady {
		if err := ValidateRealmManagementStatus(&realm.Status); err != nil {
			return false, nil, ctrlerrors.BlockedErrorf("Realm %q is not valid: %s", realmRef.String(), err)
		}
	}
	return ready, realm, nil
}

// ValidateRealmStatus validates a fully reconciled realm status, including
// the issuer URL. Use it before consuming a realm.
func ValidateRealmStatus(realmStatus *identityv1.RealmStatus) error {
	if realmStatus == nil {
		return fmt.Errorf("realmStatus is nil")
	}
	if realmStatus.IssuerUrl == "" {
		return fmt.Errorf("realmStatus.IssuerUrl is empty")
	}
	return ValidateRealmManagementStatus(realmStatus)
}

// ValidateRealmManagementStatus validates the fields needed to manage the
// realm in Keycloak. The issuer URL is not required, as it is only known
// after the realm has been synced.
func ValidateRealmManagementStatus(realmStatus *identityv1.RealmStatus) error {
	if realmStatus == nil {
		return fmt.Errorf("realmStatus is nil")
	}
	if realmStatus.AdminClientId == "" {
		return fmt.Errorf("realmStatus.AdminClientId is empty")
	}
	if realmStatus.AdminUserName == "" {
		return fmt.Errorf("realmStatus.AdminUserName is empty")
	}
	if realmStatus.AdminPassword == "" {
		return fmt.Errorf("realmStatus.AdminPassword is empty")
	}
	if realmStatus.AdminUrl == "" {
		return fmt.Errorf("realmStatus.AdminUrl is empty")
	}
	if realmStatus.AdminTokenUrl == "" {
		return fmt.Errorf("realmStatus.AdminTokenUrl is empty")
	}
	return nil
}
