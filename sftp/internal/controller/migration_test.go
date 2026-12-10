// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"path/filepath"
	"time"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	cc "github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/common/pkg/types"
	sftpv1 "github.com/telekom/controlplane/sftp/api/v1"
	instancehandler "github.com/telekom/controlplane/sftp/internal/handler/instance"
	userhandler "github.com/telekom/controlplane/sftp/internal/handler/user"
	"github.com/telekom/controlplane/sftp/internal/service"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Migration controller", func() {
	It("does not rewrite status when approval remains pending", func() {
		env := &envtest.Environment{CRDDirectoryPaths: []string{filepath.Join("..", "..", "config", "crd", "bases")}, ErrorIfCRDPathMissing: true}
		cfg, err := env.Start()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { Expect(env.Stop()).To(Succeed()) })

		scheme := runtime.NewScheme()
		RegisterSchemesOrDie(scheme)
		api, err := client.New(cfg, client.Options{Scheme: scheme})
		Expect(err).NotTo(HaveOccurred())
		gate, err := changeset.New(changeset.Options{Operator: "sftp", Mode: changeset.ModeOn}, changeset.Config{})
		Expect(err).NotTo(HaveOccurred())
		factory := service.NewNopClientManager()
		instanceHandler, err := instancehandler.New(factory)
		Expect(err).NotTo(HaveOccurred())
		instanceHandler.Gate = gate
		userHandler, err := userhandler.New(factory)
		Expect(err).NotTo(HaveOccurred())
		userHandler.Gate = gate
		instanceController := cc.NewController(instanceHandler, api, nil)
		userController := cc.NewController(userHandler, api, nil)
		testCtx := context.Background()

		checkStableStatus := func(obj types.Object, reconcile func() error) {
			key := client.ObjectKeyFromObject(obj)
			Expect(api.Create(testCtx, obj)).To(Succeed())
			Expect(reconcile()).To(Succeed())
			Expect(api.Get(testCtx, key, obj)).To(Succeed())
			processing := meta.FindStatusCondition(obj.GetConditions(), condition.ConditionTypeProcessing)
			Expect(processing).NotTo(BeNil())
			Expect(processing.Status).To(Equal(metav1.ConditionFalse))
			Expect(processing.Reason).To(Equal(condition.ReasonBlocked))
			processing.LastTransitionTime = metav1.NewTime(time.Now().Add(-time.Hour).Truncate(time.Second))
			Expect(api.Status().Update(testCtx, obj)).To(Succeed())
			Expect(api.Get(testCtx, key, obj)).To(Succeed())
			expectedConditions := append([]metav1.Condition(nil), obj.GetConditions()...)
			version := obj.GetResourceVersion()
			for range 2 {
				Expect(reconcile()).To(Succeed())
				Expect(api.Get(testCtx, key, obj)).To(Succeed())
				Expect(obj.GetConditions()).To(Equal(expectedConditions))
				Expect(obj.GetResourceVersion()).To(Equal(version))
			}
		}

		instance := &sftpv1.Instance{
			ObjectMeta: metav1.ObjectMeta{Name: "pending-instance", Namespace: "default", Labels: map[string]string{config.EnvironmentLabelKey: "test"}, Finalizers: []string{config.FinalizerName}},
			Spec:       sftpv1.InstanceSpec{SFTPServiceConfigRef: types.ObjectRef{Name: "config", Namespace: "default"}},
		}
		instanceRequest := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(instance)}
		checkStableStatus(instance, func() error {
			_, err := instanceController.Reconcile(testCtx, instanceRequest, &sftpv1.Instance{})
			return err
		})

		user := &sftpv1.User{
			ObjectMeta: metav1.ObjectMeta{Name: "pending-user", Namespace: "default", Labels: map[string]string{config.EnvironmentLabelKey: "test"}, Finalizers: []string{config.FinalizerName}},
			Spec:       sftpv1.UserSpec{InstanceRef: types.ObjectRef{Name: instance.Name, Namespace: instance.Namespace}, SSHPublicKeys: []string{"ssh-rsa test-key"}},
		}
		userRequest := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(user)}
		checkStableStatus(user, func() error {
			_, err := userController.Reconcile(testCtx, userRequest, &sftpv1.User{})
			return err
		})
	})

	It("maps dependency changes only to resources in the same environment", func() {
		mappingCtx := context.Background()
		const environment = "mapping-env"
		configRef := types.ObjectRef{Name: "mapping-config", Namespace: testNamespace}
		instanceRef := types.ObjectRef{Name: "mapping-parent", Namespace: testNamespace}
		sftpConfig := &sftpv1.SFTPServiceConfig{ObjectMeta: metav1.ObjectMeta{
			Name: configRef.Name, Namespace: configRef.Namespace, Labels: map[string]string{config.EnvironmentLabelKey: environment},
		}}
		parent := &sftpv1.Instance{ObjectMeta: metav1.ObjectMeta{
			Name: instanceRef.Name, Namespace: instanceRef.Namespace, Labels: map[string]string{config.EnvironmentLabelKey: environment},
		}}
		objects := []client.Object{
			&sftpv1.Instance{ObjectMeta: metav1.ObjectMeta{Name: "mapping-instance-same", Namespace: testNamespace, Labels: map[string]string{config.EnvironmentLabelKey: environment}}, Spec: sftpv1.InstanceSpec{SFTPServiceConfigRef: configRef}},
			&sftpv1.Instance{ObjectMeta: metav1.ObjectMeta{Name: "mapping-instance-other", Namespace: testNamespace, Labels: map[string]string{config.EnvironmentLabelKey: "other"}}, Spec: sftpv1.InstanceSpec{SFTPServiceConfigRef: configRef}},
			&sftpv1.User{ObjectMeta: metav1.ObjectMeta{Name: "mapping-user-same", Namespace: testNamespace, Labels: map[string]string{config.EnvironmentLabelKey: environment}}, Spec: sftpv1.UserSpec{InstanceRef: instanceRef, SSHPublicKeys: []string{"ssh-rsa test-key"}}},
			&sftpv1.User{ObjectMeta: metav1.ObjectMeta{Name: "mapping-user-other", Namespace: testNamespace, Labels: map[string]string{config.EnvironmentLabelKey: "other"}}, Spec: sftpv1.UserSpec{InstanceRef: instanceRef, SSHPublicKeys: []string{"ssh-rsa test-key"}}},
		}
		for _, obj := range objects {
			Expect(k8sClient.Create(mappingCtx, obj)).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(mappingCtx, obj))).To(Succeed()) })
		}

		instanceReconciler := &InstanceReconciler{Client: cachedClient}
		userReconciler := &UserReconciler{Client: cachedClient}
		Eventually(func(g Gomega) {
			for _, obj := range objects {
				cached := obj.DeepCopyObject().(client.Object)
				g.Expect(cachedClient.Get(mappingCtx, client.ObjectKeyFromObject(obj), cached)).To(Succeed())
			}
			g.Expect(instanceReconciler.MapSFTPServiceConfigToInstance(mappingCtx, sftpConfig)).To(ConsistOf(
				ctrl.Request{NamespacedName: client.ObjectKeyFromObject(objects[0])},
			))
			g.Expect(userReconciler.MapInstanceToUsers(mappingCtx, parent)).To(ConsistOf(
				ctrl.Request{NamespacedName: client.ObjectKeyFromObject(objects[2])},
			))
		}, 15*time.Second, 100*time.Millisecond).Should(Succeed())

		sftpConfig.Labels = nil
		parent.Labels = nil
		Expect(instanceReconciler.MapSFTPServiceConfigToInstance(mappingCtx, sftpConfig)).To(BeEmpty())
		Expect(userReconciler.MapInstanceToUsers(mappingCtx, parent)).To(BeEmpty())
	})

	It("reconciles annotation-only approvals and retains finalizers until deletion is approved", func() {
		env := &envtest.Environment{CRDDirectoryPaths: []string{filepath.Join("..", "..", "config", "crd", "bases")}, ErrorIfCRDPathMissing: true}
		cfg, err := env.Start()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { Expect(env.Stop()).To(Succeed()) })

		scheme := runtime.NewScheme()
		RegisterSchemesOrDie(scheme)
		manager, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme: scheme, Metrics: server.Options{BindAddress: "0"},
			Controller: crconfig.Controller{SkipNameValidation: new(true)},
		})
		Expect(err).NotTo(HaveOccurred())
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		RegisterIndexesOrDie(ctx, manager)
		gate, err := changeset.New(changeset.Options{Operator: "sftp", Mode: changeset.ModeOn}, changeset.Config{})
		Expect(err).NotTo(HaveOccurred())
		factory := service.NewNopClientManager()
		Expect((&InstanceReconciler{Client: manager.GetClient(), Scheme: scheme, ServiceFactory: factory, MigrationGate: gate}).SetupWithManager(manager)).To(Succeed())
		Expect((&UserReconciler{Client: manager.GetClient(), Scheme: scheme, ServiceFactory: factory, MigrationGate: gate}).SetupWithManager(manager)).To(Succeed())
		go func() { done <- manager.Start(ctx) }()
		DeferCleanup(func() {
			cancel()
			Expect(<-done).To(Succeed())
		})
		api, err := client.New(cfg, client.Options{Scheme: scheme})
		Expect(err).NotTo(HaveOccurred())

		instance := &sftpv1.Instance{
			ObjectMeta: metav1.ObjectMeta{Name: "migration-instance", Namespace: "default", Labels: map[string]string{config.EnvironmentLabelKey: "test"}},
			Spec:       sftpv1.InstanceSpec{SFTPServiceConfigRef: types.ObjectRef{Name: "config", Namespace: "default"}},
		}
		Expect(api.Create(ctx, instance)).To(Succeed())
		instanceKey := client.ObjectKeyFromObject(instance)
		Eventually(func(g Gomega) {
			g.Expect(api.Get(ctx, instanceKey, instance)).To(Succeed())
			g.Expect(instance.Status.Migration).NotTo(BeNil())
			ready := meta.FindStatusCondition(instance.Status.Conditions, condition.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Status).To(Equal(metav1.ConditionTrue))
			g.Expect(ready.Reason).To(Equal(condition.ReasonMigrationBlocked))
			g.Expect(ready.ObservedGeneration).To(Equal(instance.Generation))
		}, 15*time.Second, 100*time.Millisecond).Should(Succeed())
		instance.Annotations = map[string]string{changeset.ApprovalAnnotation: instance.Status.Migration.Hash}
		Expect(api.Update(ctx, instance)).To(Succeed())
		Eventually(func(g Gomega) {
			g.Expect(api.Get(ctx, instanceKey, instance)).To(Succeed())
			g.Expect(instance.Status.Migration).To(BeNil())
			g.Expect(instance.Status.LastAppliedChanges).NotTo(BeNil())
			ready := meta.FindStatusCondition(instance.Status.Conditions, condition.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Reason).To(Equal("InstanceProvided"))
		}, 15*time.Second, 100*time.Millisecond).Should(Succeed())

		user := &sftpv1.User{
			ObjectMeta: metav1.ObjectMeta{Name: "migration-user", Namespace: "default", Labels: map[string]string{config.EnvironmentLabelKey: "test"}},
			Spec:       sftpv1.UserSpec{InstanceRef: types.ObjectRef{Name: instance.Name, Namespace: instance.Namespace}, SSHPublicKeys: []string{"ssh-rsa test-key"}},
		}
		Expect(api.Create(ctx, user)).To(Succeed())
		userKey := client.ObjectKeyFromObject(user)
		Eventually(func(g Gomega) {
			g.Expect(api.Get(ctx, userKey, user)).To(Succeed())
			g.Expect(user.Status.Migration).NotTo(BeNil())
			ready := meta.FindStatusCondition(user.Status.Conditions, condition.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Status).To(Equal(metav1.ConditionTrue))
			g.Expect(ready.Reason).To(Equal(condition.ReasonMigrationBlocked))
			g.Expect(ready.ObservedGeneration).To(Equal(user.Generation))
		}, 15*time.Second, 100*time.Millisecond).Should(Succeed())
		user.Annotations = map[string]string{changeset.ApprovalAnnotation: user.Status.Migration.Hash}
		Expect(api.Update(ctx, user)).To(Succeed())
		Eventually(func(g Gomega) {
			g.Expect(api.Get(ctx, userKey, user)).To(Succeed())
			g.Expect(user.Status.Migration).To(BeNil())
			g.Expect(user.Status.LastAppliedChanges).NotTo(BeNil())
			ready := meta.FindStatusCondition(user.Status.Conditions, condition.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Reason).To(Equal("SSHPublicKeysUpdated"))
		}, 15*time.Second, 100*time.Millisecond).Should(Succeed())

		Expect(api.Delete(ctx, user)).To(Succeed())
		Eventually(func(g Gomega) {
			g.Expect(api.Get(ctx, userKey, user)).To(Succeed())
			g.Expect(user.Finalizers).To(ContainElement(config.FinalizerName))
			g.Expect(user.Status.Migration).NotTo(BeNil())
			ready := meta.FindStatusCondition(user.Status.Conditions, condition.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Status).To(Equal(metav1.ConditionTrue))
			g.Expect(ready.Reason).To(Equal(condition.ReasonMigrationBlocked))
		}, 15*time.Second, 100*time.Millisecond).Should(Succeed())
		user.Annotations[changeset.ApprovalAnnotation] = user.Status.Migration.Hash
		Expect(api.Update(ctx, user)).To(Succeed())
		Eventually(func() bool { return errors.IsNotFound(api.Get(ctx, userKey, user)) }, 15*time.Second, 100*time.Millisecond).Should(BeTrue())

		Expect(api.Delete(ctx, instance)).To(Succeed())
		Eventually(func(g Gomega) {
			g.Expect(api.Get(ctx, instanceKey, instance)).To(Succeed())
			g.Expect(instance.Finalizers).To(ContainElement(config.FinalizerName))
			g.Expect(instance.Status.Migration).NotTo(BeNil())
			ready := meta.FindStatusCondition(instance.Status.Conditions, condition.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Status).To(Equal(metav1.ConditionTrue))
			g.Expect(ready.Reason).To(Equal(condition.ReasonMigrationBlocked))
		}, 15*time.Second, 100*time.Millisecond).Should(Succeed())
		instance.Annotations[changeset.ApprovalAnnotation] = instance.Status.Migration.Hash
		Expect(api.Update(ctx, instance)).To(Succeed())
		Eventually(func() bool { return errors.IsNotFound(api.Get(ctx, instanceKey, instance)) }, 15*time.Second, 100*time.Millisecond).Should(BeTrue())
	})
})
