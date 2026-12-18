// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/internal/handler/externalidentityprovider"
	webhookv1 "github.com/telekom/controlplane/identity/internal/webhook/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ExternalIdentityProvider", func() {
	var idp *identityv1.ExternalIdentityProvider

	BeforeEach(func() {
		idp = &identityv1.ExternalIdentityProvider{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "partner-a",
				Namespace: testNamespace,
				Labels:    map[string]string{config.EnvironmentLabelKey: testNamespace},
			},
			Spec: identityv1.ExternalIdentityProviderSpec{
				Type:          "inbound",
				DisplayName:   "Partner A",
				Issuers:       []string{"https://idp.example.org/realms/partner"},
				ClientIdClaim: "azp",
			},
		}
	})

	cleanupProvider := func(p *identityv1.ExternalIdentityProvider) {
		DeferCleanup(func() {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, p))).To(Succeed())
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(p), p))
			}, timeout, interval).Should(BeTrue())
		})
	}

	createProvider := func() {
		Expect(k8sClient.Create(ctx, idp)).To(Succeed())
		cleanupProvider(idp)
	}

	expectProviderEvent := func(eventType, reason string) {
		Eventually(func(g Gomega) {
			events := &corev1.EventList{}
			g.Expect(k8sClient.List(ctx, events, client.InNamespace(idp.Namespace), client.MatchingFields{
				"involvedObject.uid": string(idp.UID), "reason": reason,
			})).To(Succeed())
			g.Expect(events.Items).To(HaveLen(1))
			g.Expect(events.Items[0].Type).To(Equal(eventType))
			g.Expect(events.Items[0].Count).To(Equal(int32(1)))
		}, timeout, interval).Should(Succeed())
	}

	expectReady := func() {
		generation := idp.Generation
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(idp), idp)).To(Succeed())
			ready := meta.FindStatusCondition(idp.Status.Conditions, condition.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Status).To(Equal(metav1.ConditionTrue))
			g.Expect(ready.ObservedGeneration).To(Equal(generation))
			g.Expect(meta.IsStatusConditionFalse(idp.Status.Conditions, condition.ConditionTypeProcessing)).To(BeTrue())
		}, timeout, interval).Should(Succeed())
	}

	It("registers a provider and observes display name updates", func() {
		createProvider()
		expectReady()
		idp.Spec.DisplayName = "Partner A Limited"
		Expect(k8sClient.Update(ctx, idp)).To(Succeed())
		expectReady()
		Expect(idp.Spec.DisplayName).To(Equal("Partner A Limited"))
	})

	It("accepts client_id and treats alternate issuer URLs as an unordered set", func() {
		idp.Spec.ClientIdClaim = "client_id"
		idp.Spec.Issuers = append(idp.Spec.Issuers, "https://[2001:db8::1]:8443/realms/partner")
		createProvider()
		expectReady()
		idp.Spec.Issuers[0], idp.Spec.Issuers[1] = idp.Spec.Issuers[1], idp.Spec.Issuers[0]
		Expect(k8sClient.Update(ctx, idp)).To(Succeed())
		beforeRemoval := idp.DeepCopy()
		idp.Spec.Issuers = idp.Spec.Issuers[:1]
		err := k8sClient.Patch(ctx, idp, client.MergeFrom(beforeRemoval))
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected issuer removal to fail, got %v", err)
	})

	It("accepts the maximum display name, issuer count and URL length", func() {
		idp.Spec.DisplayName = strings.Repeat("a", 128)
		for i := range 7 {
			idp.Spec.Issuers = append(idp.Spec.Issuers, fmt.Sprintf("https://ha-%d.example.org", i))
		}
		idp.Spec.Issuers[0] += strings.Repeat("a", 2048-len(idp.Spec.Issuers[0]))
		createProvider()
		expectReady()
	})

	It("rejects even one shared issuer and identifies its owner", func() {
		other := idp.DeepCopy()
		other.Name = "partner-b"
		other.Spec.Issuers = []string{"https://other.example.org", "https://backup.example.org"}
		idp.Spec.Issuers = append(idp.Spec.Issuers, "https://backup.example.org")
		createProvider()
		err := k8sClient.Create(ctx, other, client.DryRunAll)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an invalid issuer, got %v", err)
		Expect(err).To(MatchError(And(ContainSubstring("https://backup.example.org"), ContainSubstring(idp.Name))))
		expectReady()
	})

	It("blocks registration when the second read supplies a different environment", func() {
		handler := externalidentityprovider.HandlerExternalIdentityProvider{Reader: k8sClient}
		err := handler.CreateOrUpdate(contextutil.WithEnv(ctx, "other"), idp)
		var blocked ctrlerrors.BlockedError
		Expect(errors.As(err, &blocked)).To(BeTrue(), "expected a blocked error, got %v", err)
		Expect(blocked.IsBlocked()).To(BeTrue())
		Expect(err).To(MatchError(ContainSubstring("environment label")))
		Expect(meta.IsStatusConditionTrue(idp.GetConditions(), condition.ConditionTypeReady)).To(BeFalse())
	})

	It("reports an issuer lookup failure as an internal admission error and retries reconciliation", func() {
		lookupCtx, stop := context.WithCancel(contextutil.WithEnv(ctx, idp.Namespace))
		stop()
		validator := webhookv1.ExternalIdentityProviderValidator{Reader: k8sClient}
		_, err := validator.ValidateCreate(lookupCtx, idp)
		Expect(apierrors.IsInternalError(err)).To(BeTrue(), "expected an internal error, got %v", err)

		handler := externalidentityprovider.HandlerExternalIdentityProvider{Reader: k8sClient}
		err = handler.CreateOrUpdate(lookupCtx, idp)
		var retryable ctrlerrors.RetryableError
		Expect(errors.As(err, &retryable)).To(BeTrue())
		Expect(retryable.IsRetryable()).To(BeTrue())
		Expect(meta.IsStatusConditionTrue(idp.GetConditions(), condition.ConditionTypeReady)).To(BeFalse())
	})

	checkConflict := func(g Gomega, p, peer *identityv1.ExternalIdentityProvider) {
		g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(p), p)).To(Succeed())
		ready := meta.FindStatusCondition(p.GetConditions(), condition.ConditionTypeReady)
		g.Expect(ready).NotTo(BeNil())
		g.Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		g.Expect(ready.ObservedGeneration).To(Equal(p.Generation))
		g.Expect(ready.Reason).To(Equal(condition.ReasonBlocked))
		g.Expect(ready.Message).To(ContainSubstring(peer.Name))
	}

	It("blocks both overlapping providers when both are stored before registration", func() {
		idp.Labels = map[string]string{preAdmissionLabel: "true"}
		other := idp.DeepCopy()
		other.Name = "partner-b"
		createProvider()
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		cleanupProvider(other)
		for _, p := range []*identityv1.ExternalIdentityProvider{idp, other} {
			before := p.DeepCopy()
			p.Labels = map[string]string{config.EnvironmentLabelKey: testNamespace}
			Expect(k8sClient.Patch(ctx, p, client.MergeFrom(before))).To(Succeed())
		}
		Eventually(func(g Gomega) {
			checkConflict(g, idp, other)
			checkConflict(g, other, idp)
		}, timeout, interval).Should(Succeed())
	})

	const hold = "example.org/hold-deletion"
	release := func(p *identityv1.ExternalIdentityProvider) {
		Eventually(func() error {
			if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(p), p); err != nil {
				return client.IgnoreNotFound(err)
			}
			if !controllerutil.RemoveFinalizer(p, hold) {
				return nil
			}
			return k8sClient.Update(ctx, p)
		}, timeout, interval).Should(Succeed())
	}

	It("blocks a ready provider on a late overlap and recovers only after deletion completes", func() {
		const shared = "https://backup.example.org/realm"
		idp.Spec.Issuers = append(idp.Spec.Issuers, shared)
		other := idp.DeepCopy()
		other.Name = "partner-b"
		other.Spec.Issuers = []string{"https://other.example.org", shared}
		other.Labels[preAdmissionLabel] = "true"
		other.Finalizers = []string{hold}
		createProvider()
		expectReady()
		uid := idp.UID

		// Model a concurrent admission that reaches storage after the first registration is ready.
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		cleanupProvider(other)
		DeferCleanup(release, other)
		Eventually(func(g Gomega) {
			checkConflict(g, idp, other)
			checkConflict(g, other, idp)
		}, timeout, interval).Should(Succeed())

		Expect(k8sClient.Delete(ctx, other)).To(Succeed())
		Consistently(func(g Gomega) {
			checkConflict(g, idp, other)
		}, 3*interval, interval).Should(Succeed())
		release(other)
		expectReady()
		Expect(idp.UID).To(Equal(uid))
	})

	It("stays blocked until the last overlapping registration is gone", func() {
		idp.Labels[preAdmissionLabel] = "true"
		first := idp.DeepCopy()
		first.Name = "partner-b"
		second := idp.DeepCopy()
		second.Name = "partner-c"
		second.Spec.Issuers = []string{"https://backup.example.org"}
		idp.Spec.Issuers = append(idp.Spec.Issuers, second.Spec.Issuers...)
		for _, peer := range []*identityv1.ExternalIdentityProvider{first, second} {
			Expect(k8sClient.Create(ctx, peer)).To(Succeed())
			cleanupProvider(peer)
		}
		createProvider()
		Eventually(func(g Gomega) {
			checkConflict(g, idp, first)
			checkConflict(g, first, idp)
			checkConflict(g, second, idp)
		}, timeout, interval).Should(Succeed())

		Expect(k8sClient.Delete(ctx, first)).To(Succeed())
		Eventually(func(g Gomega) {
			checkConflict(g, idp, second)
		}, timeout, interval).Should(Succeed())
		Expect(k8sClient.Delete(ctx, second)).To(Succeed())
		expectReady()
	})

	It("reserves an issuer until the old registration has finished deleting", func() {
		other := idp.DeepCopy()
		other.Name = "partner-b"
		idp.Finalizers = []string{hold}
		createProvider()
		DeferCleanup(release, idp)
		expectReady()
		Expect(k8sClient.Delete(ctx, idp)).To(Succeed())
		Expect(k8sClient.Create(ctx, other, client.DryRunAll)).To(MatchError(ContainSubstring(idp.Name)))
		release(idp)
		Eventually(func() error {
			return k8sClient.Create(ctx, other.DeepCopy(), client.DryRunAll)
		}, timeout, interval).Should(Succeed())
	})

	It("allows the same exact issuer in another environment", func() {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "other-"}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, ns)).To(Succeed()) })
		other := idp.DeepCopy()
		other.Name = "partner-b"
		other.Namespace = ns.Name
		other.Labels[config.EnvironmentLabelKey] = ns.Name
		createProvider()
		expectReady()
		idp = other
		createProvider()
		expectReady()
	})

	It("keeps concurrent registrations with a shared issuer from both becoming ready", func() {
		other := idp.DeepCopy()
		other.Name = "partner-b"
		providers := []*identityv1.ExternalIdentityProvider{idp, other}
		results := make(chan error, len(providers))
		for _, p := range providers {
			go func() { results <- k8sClient.Create(ctx, p) }()
		}
		errs := []error{<-results, <-results}
		var created []*identityv1.ExternalIdentityProvider
		for _, p := range providers {
			if p.UID != "" {
				cleanupProvider(p)
				created = append(created, p)
			}
		}
		Expect(created).NotTo(BeEmpty())
		for _, err := range errs {
			if err != nil {
				Expect(err).To(MatchError(ContainSubstring("already registered")))
			}
		}
		checkRegistrations := func(g Gomega) {
			if len(created) == 1 {
				p := created[0]
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(p), p)).To(Succeed())
				g.Expect(condition.IsReady(p)).To(BeTrue())
				return
			}
			checkConflict(g, idp, other)
			checkConflict(g, other, idp)
		}
		Eventually(checkRegistrations, timeout, interval).Should(Succeed())
		Consistently(checkRegistrations, 3*interval, interval).Should(Succeed())
	})

	DescribeTable("rejects an invalid environment label at creation and update", func(env string) {
		invalid := idp.DeepCopy()
		if env == "" {
			delete(invalid.Labels, config.EnvironmentLabelKey)
		} else {
			invalid.Labels[config.EnvironmentLabelKey] = env
		}
		err := k8sClient.Create(ctx, invalid, client.DryRunAll)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected invalid create, got %v", err)
		Expect(err).To(MatchError(ContainSubstring(config.EnvironmentLabelKey)))
		createProvider()
		expectReady()
		idp.Labels = invalid.Labels
		err = k8sClient.Update(ctx, idp)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected invalid update, got %v", err)
		Expect(err).To(MatchError(ContainSubstring(config.EnvironmentLabelKey)))
	},
		Entry("missing", ""),
		Entry("mismatched", "other"),
	)

	It("finishes deletion after losing the label and reserves the issuer until deletion completes", func() {
		other := idp.DeepCopy()
		other.Name = "partner-b"
		idp.Labels[preAdmissionLabel] = "true"
		createProvider()
		expectReady()
		Expect(idp.Finalizers).To(ContainElement(config.FinalizerName))
		delete(idp.Labels, config.EnvironmentLabelKey)
		Expect(k8sClient.Update(ctx, idp)).To(Succeed())
		Expect(k8sClient.Create(ctx, other, client.DryRunAll)).To(MatchError(ContainSubstring(idp.Name)))
		Expect(k8sClient.Delete(ctx, idp)).To(Succeed())
		Eventually(func() error {
			return k8sClient.Create(ctx, other.DeepCopy(), client.DryRunAll)
		}, timeout, interval).Should(Succeed())
		expectProviderEvent(corev1.EventTypeNormal, "EnvironmentLabelRestored")
	})

	DescribeTable("blocks a stored provider until its environment label is corrected", func(remove bool) {
		idp.Labels[preAdmissionLabel] = "true"
		if !remove {
			idp.Labels[config.EnvironmentLabelKey] = "other"
		}
		createProvider()
		if remove {
			expectReady()
			delete(idp.Labels, config.EnvironmentLabelKey)
			Expect(k8sClient.Update(ctx, idp)).To(Succeed())
		}
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(idp), idp)).To(Succeed())
			ready := meta.FindStatusCondition(idp.Status.Conditions, condition.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			g.Expect(ready.Reason).To(Equal(condition.ReasonBlocked))
		}, timeout, interval).Should(Succeed())
		expectProviderEvent(corev1.EventTypeWarning, "InvalidEnvironmentLabel")
		idp.Labels = map[string]string{config.EnvironmentLabelKey: testNamespace}
		Expect(k8sClient.Update(ctx, idp)).To(Succeed())
		expectReady()
	},
		Entry("mismatched label at creation", false),
		Entry("label removed from a ready provider", true),
	)

	DescribeTable("rejects invalid registrations", func(change func(*identityv1.ExternalIdentityProvider)) {
		change(idp)
		err := k8sClient.Create(ctx, idp, client.DryRunAll)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected invalid registration, got %v", err)
	},
		Entry("name too long to reference", func(p *identityv1.ExternalIdentityProvider) { p.Name = strings.Repeat("a", 64) }),
		Entry("unsupported direction", func(p *identityv1.ExternalIdentityProvider) { p.Spec.Type = "outbound" }),
		Entry("empty display name", func(p *identityv1.ExternalIdentityProvider) { p.Spec.DisplayName = "" }),
		Entry("129-character display name", func(p *identityv1.ExternalIdentityProvider) {
			p.Spec.DisplayName = strings.Repeat("a", 129)
		}),
		Entry("unknown claim", func(p *identityv1.ExternalIdentityProvider) { p.Spec.ClientIdClaim = "sub" }),
		Entry("no issuers", func(p *identityv1.ExternalIdentityProvider) { p.Spec.Issuers = []string{} }),
		Entry("nine issuers", func(p *identityv1.ExternalIdentityProvider) {
			for i := range 8 {
				p.Spec.Issuers = append(p.Spec.Issuers, fmt.Sprintf("https://ha-%d.example.org", i))
			}
		}),
		Entry("2,049-character issuer", func(p *identityv1.ExternalIdentityProvider) {
			p.Spec.Issuers[0] += strings.Repeat("a", 2049-len(p.Spec.Issuers[0]))
		}),
		Entry("HTTP issuer alongside an HTTPS issuer", func(p *identityv1.ExternalIdentityProvider) {
			p.Spec.Issuers = append(p.Spec.Issuers, "http://backup.example.org/realms/partner")
		}),
		Entry("relative issuer", func(p *identityv1.ExternalIdentityProvider) { p.Spec.Issuers[0] = "/realms/partner" }),
		Entry("missing issuer host", func(p *identityv1.ExternalIdentityProvider) { p.Spec.Issuers[0] = "https:///realm" }),
		Entry("duplicate issuer", func(p *identityv1.ExternalIdentityProvider) {
			p.Spec.Issuers = append(p.Spec.Issuers, p.Spec.Issuers[0])
		}),
	)

	DescribeTable("rejects changes to the registered identity", func(field string, change func(*identityv1.ExternalIdentityProviderSpec)) {
		createProvider()
		expectReady()
		change(&idp.Spec)
		err := k8sClient.Update(ctx, idp)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected invalid update, got %v", err)
		Expect(err).To(MatchError(ContainSubstring("spec." + field)))
	},
		Entry("type", "type", func(s *identityv1.ExternalIdentityProviderSpec) { s.Type = "outbound" }),
		Entry("claim", "clientIdClaim", func(s *identityv1.ExternalIdentityProviderSpec) { s.ClientIdClaim = "client_id" }),
		Entry("replace issuer", "issuers", func(s *identityv1.ExternalIdentityProviderSpec) {
			s.Issuers[0] = "https://other.example.org"
		}),
		Entry("add issuer", "issuers", func(s *identityv1.ExternalIdentityProviderSpec) {
			s.Issuers = append(s.Issuers, "https://other.example.org")
		}),
	)
})
