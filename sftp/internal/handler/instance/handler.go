// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package instance

import (
	"context"
	"fmt"

	"github.com/pkg/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/handler"
	sftpv1 "github.com/telekom/controlplane/sftp/api/v1"
	"github.com/telekom/controlplane/sftp/internal/migration"
	"github.com/telekom/controlplane/sftp/internal/service"
)

var events = []service.RoverSftpUserModelHorizonNotificationEvents{
	service.Delete,
	service.Download,
	service.Upload,
	service.Rename,
}

var _ handler.Handler[*sftpv1.Instance] = &InstanceHandler{}

type InstanceHandler struct {
	serviceFactory service.Factory
	Gate           *changeset.Gate
}

func New(serviceFactory service.Factory) (*InstanceHandler, error) {
	if serviceFactory == nil {
		return nil, errors.New("service factory is required")
	}

	return &InstanceHandler{
		serviceFactory: serviceFactory,
	}, nil
}

func (h *InstanceHandler) CreateOrUpdate(ctx context.Context, obj *sftpv1.Instance) error {
	if obj.Spec.SFTPServiceConfigRef.IsEmpty() {
		return ctrlerrors.BlockedErrorf("SFTPServiceConfig reference is required")
	}

	log := logf.FromContext(ctx)

	sftpService, err := h.serviceFactory.ServiceFor(ctx, obj.Spec.SFTPServiceConfigRef.K8s())
	if err != nil {
		return err
	}

	conditionReady := meta.FindStatusCondition(obj.GetConditions(), condition.ConditionTypeReady)
	if conditionReady == nil || conditionReady.ObservedGeneration != obj.Generation || conditionReady.Status != v1.ConditionTrue || conditionReady.Reason == condition.ReasonMigrationBlocked {
		log.Info("Instance spec has changed, provisioning SFTP user in external service")

		sftpUser := service.RoverSftpUserModel{
			SftpUserName:              obj.Name,
			Description:               &obj.Spec.Description,
			HorizonNotificationEvents: &events,
		}
		request := struct {
			Config string
			User   service.RoverSftpUserModel
		}{obj.Spec.SFTPServiceConfigRef.String(), sftpUser}
		err = migration.Run(ctx, h.Gate, obj, "sftp-user", migration.CreateOrUpdateUser, request, func(ctx context.Context) error {
			obj.SetCondition(condition.NewProcessingCondition("Provisioning", "Instance is being provided"))
			if applyErr := sftpService.CreateOrUpdateSFTPUser(ctx, sftpUser); applyErr != nil {
				return fmt.Errorf("creating or updating SFTP user %q: %w", obj.Name, applyErr)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	obj.SetCondition(condition.NewReadyCondition("InstanceProvided", "Instance has been provided"))
	obj.SetCondition(condition.NewDoneProcessingCondition("Instance has been provided"))
	return nil
}

func (h *InstanceHandler) Delete(ctx context.Context, obj *sftpv1.Instance) error {
	if obj.Spec.SFTPServiceConfigRef.IsEmpty() {
		return nil
	}

	sftpService, err := h.serviceFactory.ServiceFor(ctx, obj.Spec.SFTPServiceConfigRef.K8s())
	if err != nil {
		return err
	}

	request := struct {
		Config string
		User   string
	}{obj.Spec.SFTPServiceConfigRef.String(), obj.Name}
	return migration.Run(ctx, h.Gate, obj, "sftp-user", migration.DeleteUser, request, func(ctx context.Context) error {
		err := sftpService.DeleteSFTPUser(ctx, obj.Name)
		if err != nil && !errors.Is(err, service.ErrNotFound) {
			return fmt.Errorf("deleting SFTP user %q: %w", obj.Name, err)
		}
		return nil
	})
}
