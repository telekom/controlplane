// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package approvalrequest_test

import (
	"context"
	"errors"
	"fmt"

	"entgo.io/ent/privacy"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	_ "github.com/mattn/go-sqlite3"
	"github.com/telekom/controlplane/controlplane-api/ent"
	entapiexposure "github.com/telekom/controlplane/controlplane-api/ent/apiexposure"
	entapplication "github.com/telekom/controlplane/controlplane-api/ent/application"
	entapprovalrequest "github.com/telekom/controlplane/controlplane-api/ent/approvalrequest"
	"github.com/telekom/controlplane/controlplane-api/ent/enttest"
	"github.com/telekom/controlplane/controlplane-api/ent/eventsubscription"
	entlistener "github.com/telekom/controlplane/controlplane-api/ent/listener"
	_ "github.com/telekom/controlplane/controlplane-api/ent/runtime"
	"github.com/telekom/controlplane/controlplane-api/ent/zone"
	"github.com/telekom/controlplane/controlplane-api/pkg/model"

	"github.com/telekom/controlplane/projector/internal/domain/approvalrequest"
	"github.com/telekom/controlplane/projector/internal/domain/shared"
	"github.com/telekom/controlplane/projector/internal/infrastructure"
	"github.com/telekom/controlplane/projector/internal/runtime"
)

// mockApprovalRequestDeps implements approvalrequest.ApprovalRequestDeps for
// testing.
type mockApprovalRequestDeps struct {
	subIDs        map[string]int // key: "namespace:name"
	subErr        error          // if non-nil, FindAPISubscriptionByMeta always returns this error
	eventSubIDs   map[string]int // key: "namespace:name"
	eventSubErr   error          // if non-nil, FindEventSubscriptionByMeta always returns this error
	agenticSubIDs map[string]int // key: "namespace:name"
	agenticSubErr error          // if non-nil, FindAgenticSubscriptionByMeta always returns this error
	fileSubIDs    map[string]int // key: "namespace:name"
	fileSubErr    error          // if non-nil, FindFileSubscriptionByMeta always returns this error
	evicted       []string       // tracks eviction calls as "namespace:name"
}

func (m *mockApprovalRequestDeps) FindAPISubscriptionByMeta(_ context.Context, namespace, name string) (int, error) {
	if m.subErr != nil {
		return 0, m.subErr
	}
	key := namespace + ":" + name
	if id, ok := m.subIDs[key]; ok {
		return id, nil
	}
	return 0, fmt.Errorf("api_subscription %s/%s: %w", namespace, name, infrastructure.ErrEntityNotFound)
}

func (m *mockApprovalRequestDeps) FindEventSubscriptionByMeta(_ context.Context, namespace, name string) (int, error) {
	if m.eventSubErr != nil {
		return 0, m.eventSubErr
	}
	key := namespace + ":" + name
	if id, ok := m.eventSubIDs[key]; ok {
		return id, nil
	}
	return 0, fmt.Errorf("event_subscription %s/%s: %w", namespace, name, infrastructure.ErrEntityNotFound)
}

func (m *mockApprovalRequestDeps) FindAgenticSubscriptionByMeta(_ context.Context, namespace, name string) (int, error) {
	if m.agenticSubErr != nil {
		return 0, m.agenticSubErr
	}
	key := namespace + ":" + name
	if id, ok := m.agenticSubIDs[key]; ok {
		return id, nil
	}
	return 0, fmt.Errorf("agentic_subscription %s/%s: %w", namespace, name, infrastructure.ErrEntityNotFound)
}

func (m *mockApprovalRequestDeps) EvictAPISubscription(namespace, name string) {
	m.evicted = append(m.evicted, namespace+":"+name)
}

func (m *mockApprovalRequestDeps) EvictEventSubscription(namespace, name string) {
	m.evicted = append(m.evicted, namespace+":"+name)
}

func (m *mockApprovalRequestDeps) EvictAgenticSubscription(namespace, name string) {
	m.evicted = append(m.evicted, namespace+":"+name)
}

func (m *mockApprovalRequestDeps) FindFileSubscriptionByMeta(_ context.Context, namespace, name string) (int, error) {
	if m.fileSubErr != nil {
		return 0, m.fileSubErr
	}
	key := namespace + ":" + name
	if id, ok := m.fileSubIDs[key]; ok {
		return id, nil
	}
	return 0, fmt.Errorf("file_subscription %s/%s: %w", namespace, name, infrastructure.ErrEntityNotFound)
}

func (m *mockApprovalRequestDeps) EvictFileSubscription(namespace, name string) {
	m.evicted = append(m.evicted, namespace+":"+name)
}

var _ = Describe("ApprovalRequest Repository", func() {
	var (
		client *ent.Client
		cache  *infrastructure.EdgeCache
		deps   *mockApprovalRequestDeps
		repo   *approvalrequest.Repository
		ctx    context.Context
		subID  int
	)

	BeforeEach(func() {
		ctx = privacy.DecisionContext(context.Background(), privacy.Allow)
		var err error
		cache, err = infrastructure.NewEdgeCache(100_000, 10<<20, 64)
		Expect(err).NotTo(HaveOccurred())
		client = enttest.Open(GinkgoT(), "sqlite3", "file:ent?mode=memory&_fk=1")

		// Seed Zone -> Team -> Application -> ApiSubscription dependency chain.
		z, err := client.Zone.Create().
			SetName("caas").
			SetVisibility(zone.VisibilityEnterprise).
			Save(ctx)
		Expect(err).NotTo(HaveOccurred())

		t, err := client.Team.Create().
			SetName("platform--narvi").
			SetEmail("narvi@example.com").
			SetNamespace("platform--narvi").
			Save(ctx)
		Expect(err).NotTo(HaveOccurred())

		app, err := client.Application.Create().
			SetName("consumer-app").
			SetNamespace("platform--narvi").
			SetOwnerTeamID(t.ID).
			SetZoneID(z.ID).
			Save(ctx)
		Expect(err).NotTo(HaveOccurred())

		// Seed a target ApiExposure + ApiSubscription.
		providerApp, err := client.Application.Create().
			SetName("provider-app").
			SetNamespace("platform--narvi").
			SetOwnerTeamID(t.ID).
			SetZoneID(z.ID).
			Save(ctx)
		Expect(err).NotTo(HaveOccurred())

		_, err = client.ApiExposure.Create().
			SetBasePath("/api/v1/users").
			SetNamespace("platform--narvi").
			SetVisibility(entapiexposure.VisibilityWorld).
			SetActive(true).
			SetFeatures([]string{}).
			SetOwnerID(providerApp.ID).
			Save(ctx)
		Expect(err).NotTo(HaveOccurred())

		sub, err := client.ApiSubscription.Create().
			SetBasePath("/api/v1/users").
			SetNamespace("platform--narvi").
			SetName("my-sub").
			SetOwnerID(app.ID).
			Save(ctx)
		Expect(err).NotTo(HaveOccurred())
		subID = sub.ID

		deps = &mockApprovalRequestDeps{
			subIDs:      map[string]int{"prod--platform--narvi:my-sub": subID},
			eventSubIDs: map[string]int{},
			fileSubIDs:  map[string]int{},
		}

		repo = approvalrequest.NewRepository(client, cache, deps)
	})

	AfterEach(func() {
		_ = client.Close()
		cache.Close()
	})

	baseData := func() *approvalrequest.ApprovalRequestData {
		return &approvalrequest.ApprovalRequestData{
			Meta: shared.Metadata{
				Namespace:   "prod--platform--narvi",
				Name:        "apisubscription--my-sub--abc123",
				Environment: "prod",
			},
			StatusPhase:   "READY",
			StatusMessage: "approval request granted",
			State:         "GRANTED",
			Action:        "subscribe",
			Strategy:      "FOUR_EYES",
			Requester: model.RequesterInfo{
				TeamName:  "narvi",
				TeamEmail: "narvi@example.com",
			},
			Decider: model.DeciderInfo{
				TeamName: "provider-team",
			},
			Decisions:             []model.Decision{},
			AvailableTransitions:  []model.AvailableTransition{},
			TargetKind:            "ApiSubscription",
			SubscriptionNamespace: "prod--platform--narvi",
			SubscriptionName:      "my-sub",
		}
	}

	Describe("Upsert", func() {
		It("attaches scoped requests to Listener and clears stale edges on retarget", func() {
			app, err := client.Application.Query().Where(entapplication.NameEQ("consumer-app")).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			exposure, err := client.ApiExposure.Query().Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			makeListener := func(name string) int {
				l, err := client.Listener.Create().SetName(name).SetNamespace("ns").SetAPIBasePath("/api/v1/users").
					SetApplicationID(app.ID).SetConsumerApplicationName("consumer-app").SetConsumerTeamName("consumer-team").
					SetProviderApplicationName("provider-app").SetProviderTeamName("provider-team").
					SetSubscriptionID(subID).SetExposureID(exposure.ID).Save(ctx)
				Expect(err).NotTo(HaveOccurred())
				return l.ID
			}
			first := makeListener("first")
			second := makeListener("second")
			data := baseData()
			data.TargetKind = approvalrequest.TargetKindListener
			data.ApprovalKey = "provider"
			data.Action = "listen-provider"
			data.SubscriptionNamespace = "ns"
			data.SubscriptionName = "first"
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			request, err := client.ApprovalRequest.Query().Where(entapprovalrequest.NameEQ(data.Meta.Name)).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(request.QueryListener().OnlyID(ctx)).To(Equal(first))
			data.ApprovalKey = "consumer"
			data.Action = "listen-consumer"
			data.SubscriptionName = "second"
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			request, err = client.ApprovalRequest.Query().Where(entapprovalrequest.NameEQ(data.Meta.Name)).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(request.QueryListener().OnlyID(ctx)).To(Equal(second))
			count, err := client.Listener.Query().Where(entlistener.NameEQ("first")).QueryApprovalRequests().Count(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(count).To(Equal(0))
			data.TargetKind = approvalrequest.TargetKindAPISubscription
			data.Action = "subscribe"
			data.SubscriptionNamespace = "prod--platform--narvi"
			data.SubscriptionName = "my-sub"
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			request, err = client.ApprovalRequest.Query().Where(entapprovalrequest.NameEQ(data.Meta.Name)).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(request.QueryAPISubscription().OnlyID(ctx)).To(Equal(subID))
			Expect(request.QueryListener().Exist(ctx)).To(BeFalse())

			agenticSub, err := client.AgenticSubscription.Create().SetBasePath("/agentic/v1/my-agent").
				SetNamespace("ns").SetName("agentic-sub").SetOwnerID(app.ID).Save(ctx)
			Expect(err).NotTo(HaveOccurred())
			deps.agenticSubIDs = map[string]int{"ns:agentic-sub": agenticSub.ID}
			data.SubscriptionNamespace = "ns"
			data.TargetKind = approvalrequest.TargetKindAgenticSubscription
			data.SubscriptionName = "agentic-sub"
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			for _, gate := range []string{"provider", "consumer"} {
				data.TargetKind = approvalrequest.TargetKindListener
				data.SubscriptionName = "second"
				data.ApprovalKey = gate
				data.Action = "listen-" + gate
				Expect(repo.Upsert(ctx, data)).To(Succeed())
				request, err = client.ApprovalRequest.Query().Where(entapprovalrequest.NameEQ(data.Meta.Name)).Only(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(request.QueryAgenticSubscription().Exist(ctx)).To(BeFalse())
				Expect(request.QueryAPISubscription().Exist(ctx)).To(BeFalse())
				Expect(request.QueryListener().OnlyID(ctx)).To(Equal(second))
				data.TargetKind = approvalrequest.TargetKindAgenticSubscription
				data.SubscriptionName = "agentic-sub"
				data.Action = "subscribe"
				Expect(repo.Upsert(ctx, data)).To(Succeed())
				request, err = client.ApprovalRequest.Query().Where(entapprovalrequest.NameEQ(data.Meta.Name)).Only(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(request.QueryAgenticSubscription().OnlyID(ctx)).To(Equal(agenticSub.ID))
				Expect(request.QueryListener().Exist(ctx)).To(BeFalse())
			}
		})

		It("retries missing Listener and refuses unscoped requests", func() {
			data := baseData()
			data.TargetKind = approvalrequest.TargetKindListener
			data.ApprovalKey = "provider"
			data.Action = "listen-provider"
			data.SubscriptionNamespace = "ns"
			data.SubscriptionName = "absent"
			Expect(errors.Is(repo.Upsert(ctx, data), runtime.ErrDependencyMissing)).To(BeTrue())
			data.ApprovalKey = ""
			Expect(repo.Upsert(ctx, data)).To(MatchError(ContainSubstring("invalid Listener approvalKey")))
		})
		It("keeps two requests for the same Listener on one non-unique edge", func() {
			app, err := client.Application.Query().Where(entapplication.NameEQ("consumer-app")).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			exposure, err := client.ApiExposure.Query().Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			listener, err := client.Listener.Create().SetName("gate").SetNamespace("ns").SetAPIBasePath("/api/v1/users").
				SetApplicationID(app.ID).SetConsumerApplicationName("consumer-app").SetConsumerTeamName("consumer-team").
				SetProviderApplicationName("provider-app").SetProviderTeamName("provider-team").
				SetSubscriptionID(subID).SetExposureID(exposure.ID).Save(ctx)
			Expect(err).NotTo(HaveOccurred())
			data := baseData()
			data.TargetKind = approvalrequest.TargetKindListener
			data.ApprovalKey = "provider"
			data.Action = "listen-provider"
			data.SubscriptionNamespace = "ns"
			data.SubscriptionName = "gate"
			data.Meta.Name = "first-request"
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			data.Meta.Name = "second-request"
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			requests, err := listener.QueryApprovalRequests().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(requests).To(HaveLen(2))
			Expect([]string{requests[0].Name, requests[1].Name}).To(ConsistOf("first-request", "second-request"))
			Expect(requests[0].QueryListener().OnlyID(ctx)).To(Equal(listener.ID))
			Expect(requests[1].QueryListener().OnlyID(ctx)).To(Equal(listener.ID))
		})
		It("should create a new approval request with subscription FK", func() {
			data := baseData()
			Expect(repo.Upsert(ctx, data)).To(Succeed())

			// Verify the approval request was created.
			ar, err := client.ApprovalRequest.Query().
				Where(
					entapprovalrequest.NamespaceEQ("prod--platform--narvi"),
					entapprovalrequest.NameEQ("apisubscription--my-sub--abc123"),
				).
				WithAPISubscription().
				Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(ar.Name).To(Equal("apisubscription--my-sub--abc123"))
			Expect(ar.Action).To(Equal("subscribe"))
			Expect(ar.Strategy.String()).To(Equal("FOUR_EYES"))
			Expect(ar.State.String()).To(Equal("GRANTED"))
			Expect(ar.StatusPhase.String()).To(Equal("READY"))
			Expect(*ar.StatusMessage).To(Equal("approval request granted"))

			// Verify subscription FK is set.
			Expect(ar.Edges.APISubscription).NotTo(BeNil())
			Expect(ar.Edges.APISubscription.ID).To(Equal(subID))
		})

		It("should create a new approval request with event subscription FK", func() {
			// Seed an EventSubscription.
			z, err := client.Zone.Query().Where(zone.NameEQ("caas")).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			t, err := client.Team.Query().Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			subscriberApp, err := client.Application.Create().
				SetName("event-consumer").
				SetNamespace("platform--narvi").
				SetOwnerTeamID(t.ID).
				SetZoneID(z.ID).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())

			eventSub, err := client.EventSubscription.Create().
				SetEventType("user.created").
				SetNamespace("platform--narvi").
				SetName("my-event-sub").
				SetDeliveryType(eventsubscription.DeliveryTypeCallback).
				SetOwnerID(subscriberApp.ID).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())

			deps.eventSubIDs["prod--platform--narvi:my-event-sub"] = eventSub.ID

			data := baseData()
			data.Meta.Name = "eventsubscription--my-event-sub--abc123"
			data.TargetKind = "EventSubscription"
			data.SubscriptionNamespace = "prod--platform--narvi"
			data.SubscriptionName = "my-event-sub"

			Expect(repo.Upsert(ctx, data)).To(Succeed())

			// Verify the approval request was created with event subscription FK.
			ar, err := client.ApprovalRequest.Query().
				Where(
					entapprovalrequest.NamespaceEQ("prod--platform--narvi"),
					entapprovalrequest.NameEQ("eventsubscription--my-event-sub--abc123"),
				).
				WithEventSubscription().
				Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(ar.Edges.EventSubscription).NotTo(BeNil())
			Expect(ar.Edges.EventSubscription.ID).To(Equal(eventSub.ID))
		})

		It("should create a new approval request with agentic subscription FK", func() {
			// Seed an AgenticSubscription.
			z, err := client.Zone.Query().Where(zone.NameEQ("caas")).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			t, err := client.Team.Query().Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			agenticConsumerApp, err := client.Application.Create().
				SetName("agentic-consumer").
				SetNamespace("platform--narvi").
				SetOwnerTeamID(t.ID).
				SetZoneID(z.ID).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())

			agenticSub, err := client.AgenticSubscription.Create().
				SetBasePath("/agentic/v1/my-agent").
				SetNamespace("platform--narvi").
				SetName("my-agentic-sub").
				SetOwnerID(agenticConsumerApp.ID).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())

			deps.agenticSubIDs = map[string]int{"prod--platform--narvi:my-agentic-sub": agenticSub.ID}

			data := baseData()
			data.Meta.Name = "agenticsubscription--my-agentic-sub--abc123"
			data.TargetKind = "AgenticSubscription"
			data.SubscriptionNamespace = "prod--platform--narvi"
			data.SubscriptionName = "my-agentic-sub"

			Expect(repo.Upsert(ctx, data)).To(Succeed())

			// Verify the approval request was created with agentic subscription FK.
			ar, err := client.ApprovalRequest.Query().
				Where(
					entapprovalrequest.NamespaceEQ("prod--platform--narvi"),
					entapprovalrequest.NameEQ("agenticsubscription--my-agentic-sub--abc123"),
				).
				WithAgenticSubscription().
				Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(ar.Edges.AgenticSubscription).NotTo(BeNil())
			Expect(ar.Edges.AgenticSubscription.ID).To(Equal(agenticSub.ID))
		})

		It("should create a new approval request with file subscription FK", func() {
			// Seed a FileSubscription.
			z, err := client.Zone.Query().Where(zone.NameEQ("caas")).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			t, err := client.Team.Query().Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			subscriberApp, err := client.Application.Create().
				SetName("file-consumer").
				SetNamespace("platform--narvi").
				SetOwnerTeamID(t.ID).
				SetZoneID(z.ID).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())

			fileSub, err := client.FileSubscription.Create().
				SetFileType("invoice").
				SetZoneName("caas").
				SetNamespace("platform--narvi").
				SetName("my-file-sub").
				SetOwnerID(subscriberApp.ID).
				SetZoneID(z.ID).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())

			deps.fileSubIDs["prod--platform--narvi:my-file-sub"] = fileSub.ID

			data := baseData()
			data.Meta.Name = "filesubscription--my-file-sub--abc123"
			data.TargetKind = "FileSubscription"
			data.SubscriptionNamespace = "prod--platform--narvi"
			data.SubscriptionName = "my-file-sub"

			Expect(repo.Upsert(ctx, data)).To(Succeed())

			// Verify the approval request was created with file subscription FK.
			ar, err := client.ApprovalRequest.Query().
				Where(
					entapprovalrequest.NamespaceEQ("prod--platform--narvi"),
					entapprovalrequest.NameEQ("filesubscription--my-file-sub--abc123"),
				).
				WithFileSubscription().
				Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(ar.Edges.FileSubscription).NotTo(BeNil())
			Expect(ar.Edges.FileSubscription.ID).To(Equal(fileSub.ID))
		})

		It("should return ErrDependencyMissing when file subscription is not cached", func() {
			data := baseData()
			data.TargetKind = "FileSubscription"
			data.SubscriptionName = "missing-file-sub"
			err := repo.Upsert(ctx, data)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, runtime.ErrDependencyMissing)).To(BeTrue())
		})

		It("should propagate non-ErrEntityNotFound errors from FindFileSubscriptionByMeta", func() {
			dbErr := errors.New("connection refused")
			failDeps := &mockApprovalRequestDeps{
				subIDs:      map[string]int{},
				eventSubIDs: map[string]int{},
				fileSubIDs:  map[string]int{},
				fileSubErr:  dbErr,
			}
			failRepo := approvalrequest.NewRepository(client, cache, failDeps)

			data := baseData()
			data.TargetKind = "FileSubscription"
			err := failRepo.Upsert(ctx, data)
			Expect(err).To(HaveOccurred())
			Expect(runtime.IsDependencyMissing(err)).To(BeFalse())
			Expect(errors.Is(err, dbErr)).To(BeTrue())
		})

		It("should return ErrDependencyMissing when subscription is not cached", func() {
			missingDeps := &mockApprovalRequestDeps{
				subIDs:      map[string]int{}, // empty -- no subscription found
				eventSubIDs: map[string]int{},
			}
			repo = approvalrequest.NewRepository(client, cache, missingDeps)

			data := baseData()
			err := repo.Upsert(ctx, data)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, runtime.ErrDependencyMissing)).To(BeTrue())
		})

		It("should return ErrDependencyMissing when event subscription is not cached", func() {
			data := baseData()
			data.TargetKind = "EventSubscription"
			data.SubscriptionName = "missing-event-sub"
			err := repo.Upsert(ctx, data)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, runtime.ErrDependencyMissing)).To(BeTrue())
		})

		It("should return ErrDependencyMissing when agentic subscription is not cached", func() {
			data := baseData()
			data.TargetKind = "AgenticSubscription"
			data.SubscriptionName = "missing-agentic-sub"
			err := repo.Upsert(ctx, data)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, runtime.ErrDependencyMissing)).To(BeTrue())
		})

		It("should propagate non-ErrEntityNotFound errors from FindAPISubscriptionByMeta", func() {
			dbErr := errors.New("connection refused")
			failDeps := &mockApprovalRequestDeps{
				subIDs:      map[string]int{},
				subErr:      dbErr,
				eventSubIDs: map[string]int{},
			}
			failRepo := approvalrequest.NewRepository(client, cache, failDeps)

			data := baseData()
			err := failRepo.Upsert(ctx, data)
			Expect(err).To(HaveOccurred())
			Expect(runtime.IsDependencyMissing(err)).To(BeFalse())
			Expect(errors.Is(err, dbErr)).To(BeTrue())
		})

		It("should propagate non-ErrEntityNotFound errors from FindEventSubscriptionByMeta", func() {
			dbErr := errors.New("connection refused")
			failDeps := &mockApprovalRequestDeps{
				subIDs:      map[string]int{},
				eventSubIDs: map[string]int{},
				eventSubErr: dbErr,
			}
			failRepo := approvalrequest.NewRepository(client, cache, failDeps)

			data := baseData()
			data.TargetKind = "EventSubscription"
			err := failRepo.Upsert(ctx, data)
			Expect(err).To(HaveOccurred())
			Expect(runtime.IsDependencyMissing(err)).To(BeFalse())
			Expect(errors.Is(err, dbErr)).To(BeTrue())
		})

		It("should update an existing approval request on conflict", func() {
			data := baseData()
			Expect(repo.Upsert(ctx, data)).To(Succeed())

			// Update state.
			data.State = "REJECTED"
			data.StatusPhase = "ERROR"
			data.StatusMessage = "approval request rejected"
			Expect(repo.Upsert(ctx, data)).To(Succeed())

			ar, err := client.ApprovalRequest.Query().
				Where(
					entapprovalrequest.NamespaceEQ("prod--platform--narvi"),
					entapprovalrequest.NameEQ("apisubscription--my-sub--abc123"),
				).
				Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(ar.State.String()).To(Equal("REJECTED"))
			Expect(ar.StatusPhase.String()).To(Equal("ERROR"))
			Expect(*ar.StatusMessage).To(Equal("approval request rejected"))
		})

		It("rolls back changed fields when the edge update fails", func() {
			data := baseData()
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			data.State = "REJECTED"
			deps.subIDs["prod--platform--narvi:my-sub"] = subID + 10000
			Expect(repo.Upsert(ctx, data)).To(HaveOccurred())
			request, err := client.ApprovalRequest.Query().Where(entapprovalrequest.NameEQ(data.Meta.Name)).Only(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(request.State.String()).To(Equal("GRANTED"))
			Expect(request.QueryAPISubscription().OnlyID(ctx)).To(Equal(subID))
		})

		It("should maintain cache entry", func() {
			data := baseData()
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			cache.Wait()

			id, ok := cache.Get("approvalrequest", "prod--platform--narvi:apisubscription--my-sub--abc123")
			Expect(ok).To(BeTrue())
			Expect(id).To(BeNumerically(">", 0))
		})

		It("should only have one row after two upserts", func() {
			data := baseData()
			Expect(repo.Upsert(ctx, data)).To(Succeed())
			Expect(repo.Upsert(ctx, data)).To(Succeed())

			count, err := client.ApprovalRequest.Query().
				Where(
					entapprovalrequest.NamespaceEQ("prod--platform--narvi"),
					entapprovalrequest.NameEQ("apisubscription--my-sub--abc123"),
				).
				Count(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(count).To(Equal(1))
		})
	})

	Describe("Delete", func() {
		It("should delete an existing approval request and clean cache", func() {
			data := baseData()
			Expect(repo.Upsert(ctx, data)).To(Succeed())

			key := approvalrequest.ApprovalRequestKey{
				Namespace:             "prod--platform--narvi",
				Name:                  "apisubscription--my-sub--abc123",
				SubscriptionNamespace: "prod--platform--narvi",
				SubscriptionName:      "my-sub",
			}
			Expect(repo.Delete(ctx, key)).To(Succeed())
			cache.Wait()

			// Verify deleted from DB.
			count, err := client.ApprovalRequest.Query().
				Where(
					entapprovalrequest.NamespaceEQ("prod--platform--narvi"),
					entapprovalrequest.NameEQ("apisubscription--my-sub--abc123"),
				).
				Count(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(count).To(Equal(0))

			// Verify cache cleaned.
			_, ok := cache.Get("approvalrequest", "prod--platform--narvi:apisubscription--my-sub--abc123")
			Expect(ok).To(BeFalse())
		})

		It("should be idempotent -- deleting a non-existent approval request succeeds", func() {
			key := approvalrequest.ApprovalRequestKey{
				Namespace: "ns",
				Name:      "nonexistent",
			}
			Expect(repo.Delete(ctx, key)).To(Succeed())
		})
	})
})
