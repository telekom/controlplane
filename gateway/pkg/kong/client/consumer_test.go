// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package client_test

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/stretchr/testify/mock"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	v1 "github.com/telekom/controlplane/gateway/api/v1"
	kong "github.com/telekom/controlplane/gateway/pkg/kong/api"
	clientpkg "github.com/telekom/controlplane/gateway/pkg/kong/client"
	mockclient "github.com/telekom/controlplane/gateway/pkg/kong/client/mock"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Consumer shared by environments", func() {
	const (
		consumerName = "eni--team"
		consumerTag  = "consumer--eni--team"
		oldCPTag     = "ei__telekom__de--managed"
	)

	var (
		av, rv   context.Context
		kongFake *fakeKong
		client   clientpkg.KongClient
	)

	newConsumer := func() *v1.Consumer {
		return &v1.Consumer{Spec: v1.ConsumerSpec{Name: consumerName}}
	}
	addConsumer := func(tags ...any) {
		kongFake.add("consumers", map[string]any{"id": "consumer-id", "username": consumerName, "custom_id": consumerName, "tags": tags})
		kongFake.add("acls", map[string]any{"id": "group-id", "group": consumerName, "consumer": map[string]any{"id": "consumer-id"}})
	}
	addPlugin := func(id, name, env string) {
		kongFake.add("plugins", map[string]any{
			"id": id, "name": name, "consumer": map[string]any{"id": "consumer-id"},
			"tags": []any{"env--" + env, "plugin--" + name, consumerTag},
		})
	}

	BeforeEach(func() {
		av = contextutil.WithEnv(context.Background(), "av")
		rv = contextutil.WithEnv(context.Background(), "rv")
		kongFake = newFakeKong()
		client = clientpkg.NewKongClient(kongFake.api())
	})

	It("adds its env tag, keeps all other tags and then writes nothing", func() {
		addConsumer(consumerTag, "env--rv", oldCPTag)

		Expect(client.CreateOrReplaceConsumer(av, newConsumer())).Error().NotTo(HaveOccurred())
		Expect(kongFake.get("consumers", "consumer-id")["tags"]).To(ConsistOf(consumerTag, "env--av", "env--rv", oldCPTag))

		kongFake.resetCalls()
		Expect(client.CreateOrReplaceConsumer(av, newConsumer())).Error().NotTo(HaveOccurred())
		Expect(client.CreateOrReplaceConsumer(rv, newConsumer())).Error().NotTo(HaveOccurred())
		Expect(kongFake.writes()).To(BeEmpty())
	})

	It("removes only its own tag and plugins while another environment is tagged", func() {
		addConsumer(consumerTag, "env--av", "env--rv", oldCPTag)
		addPlugin("plugin-av", "ip-restriction", "av")
		addPlugin("plugin-rv", "request-termination", "rv")

		Expect(client.DeleteConsumer(av, newConsumer())).To(Succeed())

		Expect(kongFake.get("consumers", "consumer-id")).To(SatisfyAll(
			HaveKeyWithValue("custom_id", consumerName),
			HaveKeyWithValue("tags", ConsistOf(consumerTag, "env--rv", oldCPTag)),
		))
		Expect(kongFake.get("plugins", "plugin-av")).To(BeNil())
		Expect(kongFake.get("plugins", "plugin-rv")).NotTo(BeNil())
		Expect(kongFake.get("acls", "group-id")).NotTo(BeNil())
	})

	It("deletes the consumer with the last environment", func() {
		addConsumer(consumerTag, "env--rv", oldCPTag)

		Expect(client.DeleteConsumer(rv, newConsumer())).To(Succeed())

		Expect(kongFake.get("consumers", "consumer-id")).To(BeNil())
	})

	It("does not delete the consumer if only another environment is tagged", func() {
		addConsumer(consumerTag, "env--rv")

		Expect(client.DeleteConsumer(av, newConsumer())).To(Succeed())

		Expect(kongFake.writes()).To(BeEmpty())
	})

	It("does not lose a tag when environments add and remove theirs at the same time", func() {
		bond := contextutil.WithEnv(context.Background(), "bond")
		for range 20 {
			kongFake = newFakeKong()
			addConsumer(consumerTag, "env--bond")

			wg := &sync.WaitGroup{}
			// Each reconcile has its own client, as in the operator.
			run := func(call func(clientpkg.KongClient) error) {
				c := clientpkg.NewKongClient(kongFake.api(), clientpkg.WithServer("http://kong"))
				wg.Go(func() {
					defer GinkgoRecover()
					Expect(call(c)).To(Succeed())
				})
			}
			for _, ctx := range []context.Context{av, rv} {
				run(func(c clientpkg.KongClient) error {
					_, err := c.CreateOrReplaceConsumer(ctx, newConsumer())
					return err
				})
			}
			run(func(c clientpkg.KongClient) error { return c.DeleteConsumer(bond, newConsumer()) })
			wg.Wait()

			Expect(kongFake.find("consumers", consumerName)).To(
				HaveKeyWithValue("tags", ConsistOf(consumerTag, "env--av", "env--rv")),
			)
		}
	})
})

var _ = Describe("CreateOrReplaceConsumer", func() {
	var (
		ctx      context.Context
		consumer *v1.Consumer
		api      *mockclient.MockKongAdminApi
		client   clientpkg.KongClient
	)

	BeforeEach(func() {
		ctx = contextutil.WithEnv(context.Background(), "test")
		consumer = &v1.Consumer{Spec: v1.ConsumerSpec{Name: "test-consumer"}}
		api = mockclient.NewMockKongAdminApi(GinkgoT())
		client = clientpkg.NewKongClient(api)
	})

	matchingConsumer := func() *kong.GetConsumerResponse {
		return &kong.GetConsumerResponse{
			HTTPResponse: &http.Response{StatusCode: http.StatusOK},
			JSON200: &kong.Consumer{
				Id: ptr("consumer-id"), Username: ptr("test-consumer"), CustomId: ptr("test-consumer"),
				Tags: &[]string{"consumer--test-consumer", "env--test"},
			},
		}
	}

	expectMembership := func() {
		api.EXPECT().ViewGroupConsumerWithResponse(mock.Anything, "test-consumer").Return(
			&kong.ViewGroupConsumerResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON200:      &kong.ConsumerGroupResponse{Data: &[]kong.ConsumerGroup{{}}},
			}, nil,
		)
	}

	It("plans a new consumer and its group without writing in migration mode", func() {
		guard, err := changeset.New(changeset.Options{Operator: "gateway", Mode: changeset.ModeOn, Kinds: clientpkg.EntityKinds}, changeset.Config{})
		Expect(err).NotTo(HaveOccurred())
		client = clientpkg.NewKongClient(api, clientpkg.WithGate(guard))
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(
			&kong.GetConsumerResponse{HTTPResponse: &http.Response{StatusCode: http.StatusNotFound}}, nil,
		)
		plan := changeset.NewPlan()

		_, err = client.CreateOrReplaceConsumer(changeset.WithPlan(ctx, plan), consumer)

		Expect(err).NotTo(HaveOccurred())
		Expect(plan.Changes()).To(HaveExactElements(
			HaveField("Kind", "consumer"),
			HaveField("Kind", "consumer_group"),
		))
	})

	It("does not upsert a matching consumer and restores its ID", func() {
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(matchingConsumer(), nil)
		expectMembership()

		result, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.Id).To(Equal(ptr("consumer-id")))
		Expect(consumer.GetProperty("kongConsumerId")).To(Equal("consumer-id"))
	})

	It("does not upsert a consumer when tags are reordered", func() {
		response := matchingConsumer()
		response.JSON200.Tags = &[]string{"env--test", "consumer--test-consumer"}
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(response, nil)
		expectMembership()

		_, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).NotTo(HaveOccurred())
	})

	It("upserts a consumer whose custom ID changed", func() {
		response := matchingConsumer()
		response.JSON200.CustomId = ptr("old-id")
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(response, nil)
		api.EXPECT().UpsertConsumerWithResponse(mock.Anything, "test-consumer", mock.Anything).Return(
			&kong.UpsertConsumerResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				Body:         []byte(`{"id":"consumer-id"}`),
			}, nil,
		)
		expectMembership()

		_, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).NotTo(HaveOccurred())
	})

	It("upserts a missing consumer", func() {
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(
			&kong.GetConsumerResponse{HTTPResponse: &http.Response{StatusCode: http.StatusNotFound}}, nil,
		)
		api.EXPECT().UpsertConsumerWithResponse(mock.Anything, "test-consumer", mock.Anything).Return(
			&kong.UpsertConsumerResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				Body:         []byte(`{"id":"consumer-id"}`),
			}, nil,
		)
		expectMembership()

		_, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).NotTo(HaveOccurred())
	})

	It("returns a consumer GET failure without writing", func() {
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(nil, errors.New("read failed"))

		_, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).To(MatchError(ContainSubstring("failed to get consumer")))
	})

	It("rejects a successful consumer read without a body", func() {
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(
			&kong.GetConsumerResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}}, nil,
		)

		_, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).To(MatchError(ContainSubstring("consumer response body is missing")))
	})

	It("fails without writing when the group membership read fails", func() {
		writes := reconcileCount("consumer", "written")
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(matchingConsumer(), nil)
		api.EXPECT().ViewGroupConsumerWithResponse(mock.Anything, "test-consumer").Return(nil, errors.New("membership failed"))

		_, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).To(MatchError(ContainSubstring("error occurred when getting consumer group")))
		after := reconcileCount("consumer", "written")
		Expect(after).To(Equal(writes))
	})

	DescribeTable("reports a malformed group membership response instead of panicking",
		func(response *kong.ViewGroupConsumerResponse, message string) {
			api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(matchingConsumer(), nil)
			api.EXPECT().ViewGroupConsumerWithResponse(mock.Anything, "test-consumer").Return(response, nil)

			_, err := client.CreateOrReplaceConsumer(ctx, consumer)
			Expect(err).To(MatchError(ContainSubstring(message)))
		},
		Entry("without a body",
			&kong.ViewGroupConsumerResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}},
			"consumer group response body is missing"),
		Entry("without data",
			&kong.ViewGroupConsumerResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON200:      &kong.ConsumerGroupResponse{},
			},
			"consumer group response data is missing"),
	)

	It("adds a consumer that is not yet in its group", func() {
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(matchingConsumer(), nil)
		api.EXPECT().ViewGroupConsumerWithResponse(mock.Anything, "test-consumer").Return(
			&kong.ViewGroupConsumerResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON200:      &kong.ConsumerGroupResponse{Data: &[]kong.ConsumerGroup{}},
			}, nil,
		)
		api.EXPECT().AddConsumerToGroupWithResponse(mock.Anything, "test-consumer", mock.Anything).Return(
			&kong.AddConsumerToGroupResponse{HTTPResponse: &http.Response{StatusCode: http.StatusCreated}}, nil,
		).Once()

		_, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).NotTo(HaveOccurred())
	})

	It("reports a rejected group membership write", func() {
		api.EXPECT().GetConsumerWithResponse(mock.Anything, "test-consumer").Return(matchingConsumer(), nil)
		api.EXPECT().ViewGroupConsumerWithResponse(mock.Anything, "test-consumer").Return(
			&kong.ViewGroupConsumerResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON200:      &kong.ConsumerGroupResponse{Data: &[]kong.ConsumerGroup{}},
			}, nil,
		)
		api.EXPECT().AddConsumerToGroupWithResponse(mock.Anything, "test-consumer", mock.Anything).Return(
			&kong.AddConsumerToGroupResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusBadRequest},
				Body:         []byte(`{"name":"schema violation","message":"group is required"}`),
			}, nil,
		)

		_, err := client.CreateOrReplaceConsumer(ctx, consumer)
		Expect(err).To(MatchError(ContainSubstring("failed to add consumer to group")))
	})
})
