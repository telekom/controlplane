// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"context"

	"entgo.io/ent/privacy"
	_ "github.com/mattn/go-sqlite3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/telekom/controlplane/controlplane-api/ent"
	"github.com/telekom/controlplane/controlplane-api/ent/enttest"
	entdelivery "github.com/telekom/controlplane/controlplane-api/ent/listenerdelivery"
	_ "github.com/telekom/controlplane/controlplane-api/ent/runtime"
	"github.com/telekom/controlplane/controlplane-api/ent/zone"
	"github.com/telekom/controlplane/projector/internal/domain/shared"
	"github.com/telekom/controlplane/projector/internal/infrastructure"
	projectorruntime "github.com/telekom/controlplane/projector/internal/runtime"
)

var _ = Describe("ListenerDelivery repository", func() {
	var (
		ctx      context.Context
		client   *ent.Client
		cache    *infrastructure.EdgeCache
		repo     *Repository
		observer *ent.Application
		data     *Data
	)
	BeforeEach(func() {
		ctx = privacy.DecisionContext(context.Background(), privacy.Allow)
		var err error
		cache, err = infrastructure.NewEdgeCache(100_000, 10<<20, 64)
		Expect(err).NotTo(HaveOccurred())
		client = enttest.Open(GinkgoT(), "sqlite3", "file:listenerdelivery?mode=memory&_fk=1")
		repo = NewRepository(client, infrastructure.NewIDResolver(client, cache, infrastructure.WithNegativeCacheTTL(0)))
		z := client.Zone.Create().SetName("zone").SetVisibility(zone.VisibilityEnterprise).SaveX(ctx)
		t := client.Team.Create().SetName("team").SetNamespace("team").SetEmail("team@example.com").SaveX(ctx)
		observer = client.Application.Create().SetName("observer").SetNamespace("prod--team").SetOwnerTeamID(t.ID).SetZoneID(z.ID).SaveX(ctx)
		data = &Data{Meta: shared.NewMetadata("prod--team", "observer-spectre", nil),
			ApplicationNamespace: "prod--team", ApplicationName: "observer",
			DeliveryType: "SERVER_SENT_EVENT"}
	})
	AfterEach(func() {
		Expect(client.Close()).To(Succeed())
		cache.Close()
	})

	It("stores, updates and deletes the delivery settings of the observer application", func() {
		Expect(repo.Upsert(ctx, data)).To(Succeed())
		delivery := observer.QueryListenerDelivery().OnlyX(ctx)
		Expect(delivery.DeliveryType).To(Equal(entdelivery.DeliveryTypeServerSentEvent))
		Expect(delivery.SseURL).To(BeNil())

		data.SseURL = "https://sse.example.com/sub"
		Expect(repo.Upsert(ctx, data)).To(Succeed())
		Expect(observer.QueryListenerDelivery().OnlyX(ctx).SseURL).To(HaveValue(Equal("https://sse.example.com/sub")))

		data.DeliveryType, data.CallbackURL, data.SseURL = "CALLBACK", "https://cb.example.com", ""
		Expect(repo.Upsert(ctx, data)).To(Succeed())
		delivery = observer.QueryListenerDelivery().OnlyX(ctx)
		Expect(delivery.DeliveryType).To(Equal(entdelivery.DeliveryTypeCallback))
		Expect(delivery.CallbackURL).To(HaveValue(Equal("https://cb.example.com")))
		Expect(delivery.SseURL).To(BeNil())

		Expect(repo.Delete(ctx, Key{Namespace: "prod--team", Name: "observer-spectre"})).To(Succeed())
		Expect(observer.QueryListenerDelivery().ExistX(ctx)).To(BeFalse())
	})

	It("keeps the last ready SSE URL while Spectre is not ready", func() {
		data.KeepSseURL = true
		Expect(repo.Upsert(ctx, data)).To(Succeed())
		Expect(observer.QueryListenerDelivery().OnlyX(ctx).SseURL).To(BeNil())

		data.KeepSseURL, data.SseURL = false, "https://sse.example.com/sub"
		Expect(repo.Upsert(ctx, data)).To(Succeed())

		data.KeepSseURL, data.SseURL = true, ""
		Expect(repo.Upsert(ctx, data)).To(Succeed())
		Expect(observer.QueryListenerDelivery().OnlyX(ctx).SseURL).To(HaveValue(Equal("https://sse.example.com/sub")))

		data.KeepSseURL = false
		Expect(repo.Upsert(ctx, data)).To(Succeed())
		Expect(observer.QueryListenerDelivery().OnlyX(ctx).SseURL).To(BeNil())
	})

	It("reports a missing observer application as a dependency", func() {
		data.ApplicationName = "missing"
		err := repo.Upsert(ctx, data)
		Expect(projectorruntime.IsDependencyMissing(err)).To(BeTrue())
		Expect(client.ListenerDelivery.Query().CountX(ctx)).To(BeZero())
	})
})
