// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package interceptor_test

import (
	"context"

	entgen "github.com/telekom/controlplane/controlplane-api/ent"
	"github.com/telekom/controlplane/controlplane-api/ent/application"
	"github.com/telekom/controlplane/controlplane-api/ent/approval"
	"github.com/telekom/controlplane/controlplane-api/ent/approvalrequest"
	"github.com/telekom/controlplane/controlplane-api/ent/listenerdelivery"
	"github.com/telekom/controlplane/controlplane-api/internal/interceptor"
	"github.com/telekom/controlplane/controlplane-api/internal/testutil"
	"github.com/telekom/controlplane/controlplane-api/internal/viewer"
	"github.com/telekom/controlplane/controlplane-api/pkg/model"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("TeamFilterInterceptor", func() {
	var client *entgen.Client

	BeforeEach(func() {
		client = testutil.NewTestClient(GinkgoT())
		client.Intercept(interceptor.TeamFilterInterceptor())
	})

	AfterEach(func() {
		client.Close()
	})

	// viewerCtx creates a context with the given viewer (no privacy bypass,
	// so the team-filter interceptor is exercised).
	viewerCtx := func(v *viewer.Viewer) context.Context {
		return viewer.NewContext(context.Background(), v)
	}

	seed := func() {
		testutil.SeedStandard(client)
	}

	Context("when viewer is nil or empty", func() {
		BeforeEach(func() { seed() })

		It("should pass through without filtering", func() {
			// No viewer in context — interceptor skips, privacy will handle denial.
			// We use AllowContext to bypass privacy so we can observe the pass-through.
			ctx := testutil.AllowContext()
			teams, err := client.Team.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(teams).To(HaveLen(2))
		})

		It("should deny Listener queries without a viewer", func() {
			_, err := client.Listener.Query().All(context.Background())
			Expect(err).To(HaveOccurred())
		})

		It("should pass through without filtering", func() {
			// AllowContext bypasses privacy (which would deny empty teams in production).
			ctx := viewer.NewContext(testutil.AllowContext(), &viewer.Viewer{Teams: []string{}})
			teams, err := client.Team.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(teams).To(HaveLen(2))
		})
	})

	Context("when viewer is admin", func() {
		BeforeEach(func() { seed() })

		adminCtx := func() context.Context {
			return viewerCtx(&viewer.Viewer{Admin: true})
		}

		DescribeTable("should see all entities",
			func(queryAll func(context.Context) (int, error), expectedLen int) {
				count, err := queryAll(adminCtx())
				Expect(err).NotTo(HaveOccurred())
				Expect(count).To(Equal(expectedLen))
			},
			Entry("teams", func(ctx context.Context) (int, error) {
				r, e := client.Team.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("applications", func(ctx context.Context) (int, error) {
				r, e := client.Application.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("exposures", func(ctx context.Context) (int, error) {
				r, e := client.ApiExposure.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("subscriptions", func(ctx context.Context) (int, error) {
				r, e := client.ApiSubscription.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("approvals", func(ctx context.Context) (int, error) {
				r, e := client.Approval.Query().All(ctx)
				return len(r), e
			}, 4),
			Entry("approval requests", func(ctx context.Context) (int, error) {
				r, e := client.ApprovalRequest.Query().All(ctx)
				return len(r), e
			}, 3),
			Entry("listeners", func(ctx context.Context) (int, error) {
				r, e := client.Listener.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("members", func(ctx context.Context) (int, error) {
				r, e := client.Member.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("event exposures", func(ctx context.Context) (int, error) {
				r, e := client.EventExposure.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("event subscriptions", func(ctx context.Context) (int, error) {
				r, e := client.EventSubscription.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("permission sets", func(ctx context.Context) (int, error) {
				r, e := client.PermissionSet.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("mcp servers", func(ctx context.Context) (int, error) {
				r, e := client.McpServer.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("agentic exposures", func(ctx context.Context) (int, error) {
				r, e := client.AgenticExposure.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("agentic subscriptions", func(ctx context.Context) (int, error) {
				r, e := client.AgenticSubscription.Query().All(ctx)
				return len(r), e
			}, 1),
		)
	})

	Context("when viewer belongs to team-alpha", func() {
		BeforeEach(func() { seed() })

		alphaCtx := func() context.Context {
			return viewerCtx(&viewer.Viewer{Teams: []string{"team-alpha"}})
		}

		DescribeTable("should only see team-alpha's entities",
			func(queryAll func(context.Context) (int, error), expectedLen int) {
				count, err := queryAll(alphaCtx())
				Expect(err).NotTo(HaveOccurred())
				Expect(count).To(Equal(expectedLen))
			},
			Entry("teams", func(ctx context.Context) (int, error) {
				r, e := client.Team.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("applications", func(ctx context.Context) (int, error) {
				r, e := client.Application.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("exposures", func(ctx context.Context) (int, error) {
				r, e := client.ApiExposure.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("subscriptions (team-alpha has none)", func(ctx context.Context) (int, error) {
				r, e := client.ApiSubscription.Query().All(ctx)
				return len(r), e
			}, 0),
			Entry("approvals (team-alpha is target provider)", func(ctx context.Context) (int, error) {
				r, e := client.Approval.Query().All(ctx)
				return len(r), e
			}, 3),
			Entry("approval requests (team-alpha is target provider)", func(ctx context.Context) (int, error) {
				r, e := client.ApprovalRequest.Query().All(ctx)
				return len(r), e
			}, 3),
			Entry("listeners (team-alpha is provider)", func(ctx context.Context) (int, error) {
				r, e := client.Listener.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("members", func(ctx context.Context) (int, error) {
				r, e := client.Member.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("event exposures (team-alpha owns one)", func(ctx context.Context) (int, error) {
				r, e := client.EventExposure.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("event subscriptions (team-alpha has none)", func(ctx context.Context) (int, error) {
				r, e := client.EventSubscription.Query().All(ctx)
				return len(r), e
			}, 0),
			Entry("permission sets (team-alpha owns one)", func(ctx context.Context) (int, error) {
				r, e := client.PermissionSet.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("agentic exposures (team-alpha owns one)", func(ctx context.Context) (int, error) {
				r, e := client.AgenticExposure.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("agentic subscriptions (team-alpha has none)", func(ctx context.Context) (int, error) {
				r, e := client.AgenticSubscription.Query().All(ctx)
				return len(r), e
			}, 0),
		)

		// PermissionSet exposes access-control data, so beyond the row-count
		// checks above, verify the actual returned row and owner-team to
		// guard against leakage of another team's permissions.
		It("should return only team-alpha's own permission set, scoped correctly", func() {
			ctx := alphaCtx()
			result, err := client.PermissionSet.Query().
				WithOwnerApplication(func(q *entgen.ApplicationQuery) {
					q.WithOwnerTeam()
				}).
				All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(1))
			Expect(result[0].Edges.OwnerApplication.Edges.OwnerTeam.Name).To(Equal("team-alpha"))
		})

		It("should not leak team-beta's permission sets to a team-alpha-only viewer", func() {
			// team-beta viewer must not see team-alpha's permission set.
			ctx := viewerCtx(&viewer.Viewer{Teams: []string{"team-beta"}})
			result, err := client.PermissionSet.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeEmpty())
		})

		// AgenticExposure/AgenticSubscription carry the same cross-tenant sensitivity
		// as their API/event counterparts, so verify the same leak-proof scoping here.
		It("should return only team-alpha's own agentic exposure, scoped correctly", func() {
			ctx := alphaCtx()
			result, err := client.AgenticExposure.Query().
				WithOwner(func(q *entgen.ApplicationQuery) {
					q.WithOwnerTeam()
				}).
				All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(1))
			Expect(result[0].Edges.Owner.Edges.OwnerTeam.Name).To(Equal("team-alpha"))
		})

		It("should not leak team-alpha's agentic exposure to a team-beta-only viewer", func() {
			// team-beta viewer must not see team-alpha's agentic exposure via a direct query,
			// even though team-beta legitimately subscribes to it (that access is only via
			// the reduced AgenticExposureInfo cross-tenant resolver, not a direct entity query).
			ctx := viewerCtx(&viewer.Viewer{Teams: []string{"team-beta"}})
			result, err := client.AgenticExposure.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeEmpty())
		})

		It("should not leak team-beta's agentic subscription to a team-alpha-only viewer", func() {
			// team-alpha viewer must not see team-beta's agentic subscription via a direct
			// query, even though team-alpha owns the target exposure (that access is only via
			// the reduced AgenticSubscriptionInfo cross-tenant resolver, not a direct entity query).
			ctx := alphaCtx()
			result, err := client.AgenticSubscription.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeEmpty())
		})
	})

	Context("when viewer belongs to both teams", func() {
		BeforeEach(func() { seed() })

		bothCtx := func() context.Context {
			return viewerCtx(&viewer.Viewer{Teams: []string{"team-alpha", "team-beta"}})
		}

		DescribeTable("should see all entities",
			func(queryAll func(context.Context) (int, error), expectedLen int) {
				count, err := queryAll(bothCtx())
				Expect(err).NotTo(HaveOccurred())
				Expect(count).To(Equal(expectedLen))
			},
			Entry("teams", func(ctx context.Context) (int, error) {
				r, e := client.Team.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("applications", func(ctx context.Context) (int, error) {
				r, e := client.Application.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("exposures", func(ctx context.Context) (int, error) {
				r, e := client.ApiExposure.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("subscriptions", func(ctx context.Context) (int, error) {
				r, e := client.ApiSubscription.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("listeners", func(ctx context.Context) (int, error) {
				r, e := client.Listener.Query().All(ctx)
				return len(r), e
			}, 2),
			Entry("event exposures", func(ctx context.Context) (int, error) {
				r, e := client.EventExposure.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("event subscriptions", func(ctx context.Context) (int, error) {
				r, e := client.EventSubscription.Query().All(ctx)
				return len(r), e
			}, 1),
			Entry("permission sets", func(ctx context.Context) (int, error) {
				r, e := client.PermissionSet.Query().All(ctx)
				return len(r), e
			}, 1),
		)
	})

	Context("when observer, consumer and provider are different teams", func() {
		BeforeEach(func() {
			s := testutil.SeedStandard(client)
			ctx := testutil.AllowContext()
			team := client.Team.Create().
				SetNamespace("default").SetName("team-listener").SetEmail("listener@test.dev").SetGroup(s.GroupA).SaveX(ctx)
			application := client.Application.Create().
				SetNamespace("default").SetName("app-listener").SetOwnerTeam(team).SetZone(s.ZoneEU).SaveX(ctx)
			client.Listener.Update().SetApplication(application).ExecX(ctx)
			client.ApprovalRequest.Create().
				SetNamespace("prod").SetName("listener--listener-ready--consumer-req-1").
				SetAction("listen-consumer").
				SetRequester(model.RequesterInfo{TeamName: "team-listener"}).
				SetDecider(model.DeciderInfo{TeamName: "team-beta"}).
				SetDeciderTeamName("team-beta").
				SetListener(s.ListenerReady).
				SaveX(ctx)
		})

		listenerGateActions := func(ctx context.Context) (approvalActions, requestActions []string) {
			approvals, err := client.Approval.Query().Where(approval.HasListener()).All(ctx)
			Expect(err).NotTo(HaveOccurred())
			for _, a := range approvals {
				approvalActions = append(approvalActions, a.Action)
			}
			requests, err := client.ApprovalRequest.Query().Where(approvalrequest.HasListener()).All(ctx)
			Expect(err).NotTo(HaveOccurred())
			for _, r := range requests {
				requestActions = append(requestActions, r.Action)
			}
			return approvalActions, requestActions
		}

		DescribeTable("should show Listeners to all parties and each gate to its decider and the observer",
			func(teamName string, expectedActions []string) {
				ctx := viewerCtx(&viewer.Viewer{Teams: []string{teamName}})
				listeners, err := client.Listener.Query().All(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(listeners).To(HaveLen(2))

				approvalActions, requestActions := listenerGateActions(ctx)
				Expect(approvalActions).To(ConsistOf(expectedActions))
				Expect(requestActions).To(ConsistOf(expectedActions))
			},
			Entry("observer sees both gates", "team-listener", []string{"listen-provider", "listen-consumer"}),
			Entry("consumer sees only the consumer gate", "team-beta", []string{"listen-consumer"}),
			Entry("provider sees only the provider gate", "team-alpha", []string{"listen-provider"}),
		)
	})

	Context("when viewer is unrelated to the Listener", func() {
		BeforeEach(func() { seed() })

		It("should not see Listeners or approval workflows", func() {
			ctx := viewerCtx(&viewer.Viewer{Teams: []string{"team-gamma"}})
			listeners, err := client.Listener.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(listeners).To(BeEmpty())

			approvals, err := client.Approval.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(approvals).To(BeEmpty())

			requests, err := client.ApprovalRequest.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(requests).To(BeEmpty())
		})
	})

	Context("when an observer application has listener delivery settings", func() {
		It("should show them only to the observer team", func() {
			s := testutil.SeedStandard(client)
			client.ListenerDelivery.Create().
				SetNamespace("prod--team-beta").SetName("app-beta").
				SetDeliveryType(listenerdelivery.DeliveryTypeServerSentEvent).
				SetSseURL("https://sse.example.com/sub-1").
				SetApplication(s.AppBeta).
				ExecX(testutil.AllowContext())

			observerCtx := viewerCtx(&viewer.Viewer{Teams: []string{"team-beta"}})
			delivery, err := client.Application.Query().
				Where(application.ID(s.AppBeta.ID)).
				QueryListenerDelivery().
				Only(observerCtx)
			Expect(err).NotTo(HaveOccurred())
			Expect(delivery.SseURL).To(HaveValue(Equal("https://sse.example.com/sub-1")))

			otherCtx := viewerCtx(&viewer.Viewer{Teams: []string{"team-alpha"}})
			deliveries, err := client.ListenerDelivery.Query().All(otherCtx)
			Expect(err).NotTo(HaveOccurred())
			Expect(deliveries).To(BeEmpty())
		})
	})

	Context("when Listener has no subscription or exposure yet", func() {
		BeforeEach(func() {
			s := testutil.SeedStandard(client)
			ctx := testutil.AllowContext()
			observerTeam := client.Team.Create().
				SetNamespace("default").SetName("team-observer").SetEmail("observer@test.dev").SetGroup(s.GroupA).SaveX(ctx)
			observerApp := client.Application.Create().
				SetNamespace("default").SetName("app-observer").SetOwnerTeam(observerTeam).SetZone(s.ZoneEU).SaveX(ctx)
			client.Listener.Update().
				SetApplication(observerApp).
				ClearSubscription().
				ClearExposure().
				ExecX(ctx)
		})

		DescribeTable("should stay visible to observer, consumer, and provider teams",
			func(teamName string, expectedApprovals, expectedRequests int) {
				ctx := viewerCtx(&viewer.Viewer{Teams: []string{teamName}})
				listeners, err := client.Listener.Query().All(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(listeners).To(HaveLen(2))

				approvals, err := client.Approval.Query().All(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(approvals).To(HaveLen(expectedApprovals))

				requests, err := client.ApprovalRequest.Query().All(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(requests).To(HaveLen(expectedRequests))
			},
			Entry("observer team", "team-observer", 2, 1),
			Entry("consumer team", "team-beta", 3, 2),
			Entry("provider team", "team-alpha", 3, 3),
		)

		It("should remain hidden from an unrelated team", func() {
			ctx := viewerCtx(&viewer.Viewer{Teams: []string{"team-gamma"}})
			Expect(client.Listener.Query().All(ctx)).To(BeEmpty())
			Expect(client.Approval.Query().All(ctx)).To(BeEmpty())
			Expect(client.ApprovalRequest.Query().All(ctx)).To(BeEmpty())
		})
	})

	Context("public entities (no team filtering)", func() {
		BeforeEach(func() { seed() })

		It("should not filter zones", func() {
			ctx := viewerCtx(&viewer.Viewer{Teams: []string{"team-alpha"}})
			zones, err := client.Zone.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(zones).To(HaveLen(1))
		})

		It("should not filter groups", func() {
			ctx := viewerCtx(&viewer.Viewer{Teams: []string{"team-alpha"}})
			groups, err := client.Group.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(groups).To(HaveLen(2))
		})

		It("should not filter mcp servers even for a different team", func() {
			// McpServerAlpha is owned by team-alpha, but a team-beta viewer should still see it
			// since McpServer is a public catalogue entity (mirrors Api/EventType).
			ctx := viewerCtx(&viewer.Viewer{Teams: []string{"team-beta"}})
			servers, err := client.McpServer.Query().All(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(servers).To(HaveLen(1))
		})
	})

	Context("file domain entities", func() {
		var fileApprovalName string
		var fileApprovalRequestName string

		BeforeEach(func() {
			s := testutil.SeedStandard(client)
			ctx := testutil.AllowContext()

			fileType, err := client.FileType.Create().
				SetNamespace("default").
				SetFileType("invoice").
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())
			exposure, err := client.FileExposure.UpdateOne(s.FileExposureAlpha).
				SetFileTypeDef(fileType).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())
			subscription, err := client.FileSubscription.UpdateOne(s.FileSubscriptionAlpha).
				SetTarget(exposure).
				SetFileTypeDef(fileType).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())

			fileApprovalName = "filesubscription--filesub-invoice"
			_, err = client.Approval.Create().
				SetNamespace("prod").
				SetName(fileApprovalName).
				SetAction("ALLOW").
				SetRequester(model.RequesterInfo{TeamName: "team-beta"}).
				SetDecider(model.DeciderInfo{TeamName: "team-alpha"}).
				SetDeciderTeamName("team-alpha").
				SetFileSubscription(subscription).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())

			fileApprovalRequestName = fileApprovalName + "--req-1"
			_, err = client.ApprovalRequest.Create().
				SetNamespace("prod").
				SetName(fileApprovalRequestName).
				SetAction("ALLOW").
				SetRequester(model.RequesterInfo{TeamName: "team-beta"}).
				SetDecider(model.DeciderInfo{TeamName: "team-alpha"}).
				SetDeciderTeamName("team-alpha").
				SetFileSubscription(subscription).
				Save(ctx)
			Expect(err).NotTo(HaveOccurred())
		})

		DescribeTable("should filter direct entities by owner and keep FileType public",
			func(teamName string, expectedExposures, expectedSubscriptions int) {
				ctx := viewerCtx(&viewer.Viewer{Teams: []string{teamName}})

				exposures, err := client.FileExposure.Query().All(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(exposures).To(HaveLen(expectedExposures))

				subscriptions, err := client.FileSubscription.Query().All(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(subscriptions).To(HaveLen(expectedSubscriptions))

				fileTypes, err := client.FileType.Query().All(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(fileTypes).To(HaveLen(1))
			},
			Entry("provider team", "team-alpha", 1, 0),
			Entry("requester team", "team-beta", 0, 1),
		)

		DescribeTable("should expose file approvals to provider and requester teams",
			func(teamName string) {
				ctx := viewerCtx(&viewer.Viewer{Teams: []string{teamName}})

				approvalCount, err := client.Approval.Query().
					Where(approval.NameEQ(fileApprovalName)).
					Count(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(approvalCount).To(Equal(1))

				requestCount, err := client.ApprovalRequest.Query().
					Where(approvalrequest.NameEQ(fileApprovalRequestName)).
					Count(ctx)
				Expect(err).NotTo(HaveOccurred())
				Expect(requestCount).To(Equal(1))
			},
			Entry("provider team", "team-alpha"),
			Entry("requester team", "team-beta"),
		)
	})

	Context("when an unsupported query type is encountered", func() {
		It("should return an error", func() {
			ctx := viewerCtx(&viewer.Viewer{Teams: []string{"team-alpha"}})

			i := interceptor.TeamFilterInterceptor()
			// Traverse wraps the interceptor around a no-op querier so we can invoke it directly.
			querier := i.Intercept(entgen.QuerierFunc(func(_ context.Context, _ entgen.Query) (entgen.Value, error) {
				return nil, nil
			}))
			_, err := querier.Query(ctx, "unsupported-query-type")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("unsupported query type"))
		})
	})
})
