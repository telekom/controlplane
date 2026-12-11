// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/gkampitakis/go-snaps/match"
	"github.com/gkampitakis/go-snaps/snaps"
	"github.com/gofiber/fiber/v2"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cserver "github.com/telekom/controlplane/common-server/pkg/server"
	"github.com/telekom/controlplane/common-server/pkg/server/middleware/security"
	securitymock "github.com/telekom/controlplane/common-server/pkg/server/middleware/security/mock"
	cstore "github.com/telekom/controlplane/common-server/pkg/store"
	"github.com/telekom/controlplane/file-manager/api"
	filefake "github.com/telekom/controlplane/file-manager/api/fake"
	"github.com/telekom/controlplane/rover-server/internal/file"
	"k8s.io/client-go/rest"
	kconfig "sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/stretchr/testify/mock"
	eventv1 "github.com/telekom/controlplane/event/api/v1"
	"github.com/telekom/controlplane/rover-server/internal/config"
	"github.com/telekom/controlplane/rover-server/internal/oaslint"
	"github.com/telekom/controlplane/rover-server/internal/server"
	"github.com/telekom/controlplane/rover-server/pkg/log"
	"github.com/telekom/controlplane/rover-server/pkg/store"
	"github.com/telekom/controlplane/rover-server/test/mocks"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
)

const (
	mockObjectStore = true
)

var ctx context.Context
var cancel context.CancelFunc
var teamReadToken = securitymock.NewMockAccessToken("poc", "eni", "hyperion", []string{"tardis:team:read"})
var teamToken = securitymock.NewMockAccessToken("poc", "eni", "hyperion", []string{"tardis:team:all"})
var groupReadToken = securitymock.NewMockAccessToken("poc", "eni", "hyperion", []string{"tardis:group:read"})
var groupToken = securitymock.NewMockAccessToken("poc", "eni", "hyperion", []string{"tardis:group:all"})
var adminReadToken = securitymock.NewMockAccessToken("poc", "eni", "hyperion", []string{"tardis:admin:read"})
var adminToken = securitymock.NewMockAccessToken("poc", "eni", "hyperion", []string{"tardis:admin:all"})
var teamNoResources = securitymock.NewMockAccessToken("poc", "eni", "nohyper", []string{"tardis:team:all"})
var app *fiber.App
var mockFileManager *filefake.MockFileManager
var stores *store.Stores

func TestController(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Controller Suite")
}

var InitOrDie = func(ctx context.Context, cfg *rest.Config) {
	if mockObjectStore {
		stores = &store.Stores{}

		stores.RoverStore = mocks.NewRoverStoreMock(GinkgoT())
		stores.RoverSecretStore = stores.RoverStore
		stores.RoverRedactedStore = stores.RoverStore
		stores.APISpecificationStore = mocks.NewAPISpecificationStoreMock(GinkgoT())
		stores.RoadmapStore = mocks.NewRoadmapStoreMock(GinkgoT())
		stores.APISubscriptionStore = mocks.NewAPISubscriptionStoreMock(GinkgoT())
		stores.APIExposureStore = mocks.NewAPIExposureStoreMock(GinkgoT())
		stores.ApplicationStore = mocks.NewApplicationStoreMock(GinkgoT())
		stores.ApplicationSecretStore = stores.ApplicationStore
		stores.ZoneStore = mocks.NewZoneStoreMock(GinkgoT())
		stores.EventSpecificationStore = mocks.NewEventSpecificationStoreMock(GinkgoT())
		stores.FileSpecificationStore = mocks.NewFileSpecificationStoreMock(GinkgoT())
		stores.ApiChangelogStore = mocks.NewApiChangelogStoreMock(GinkgoT())
		mcpSpecificationMock := mocks.NewMockObjectStore[*roverv1.McpSpecification](GinkgoT())
		mcpSpecificationMock.EXPECT().List(mock.Anything, mock.Anything).Return(
			&cstore.ListResponse[*roverv1.McpSpecification]{Items: []*roverv1.McpSpecification{}}, nil).Maybe()
		stores.McpSpecificationStore = mcpSpecificationMock

		eventExposureMock := mocks.NewMockObjectStore[*eventv1.EventExposure](GinkgoT())
		eventExposureMock.EXPECT().List(mock.Anything, mock.Anything).Return(
			&cstore.ListResponse[*eventv1.EventExposure]{Items: []*eventv1.EventExposure{}}, nil).Maybe()
		stores.EventExposureStore = eventExposureMock

		stores.EventSubscriptionStore = mocks.NewEventSubscriptionStoreMock(GinkgoT())

		eventConfigMock := mocks.NewMockObjectStore[*eventv1.EventConfig](GinkgoT())
		eventConfigMock.EXPECT().List(mock.Anything, mock.Anything).Return(
			&cstore.ListResponse[*eventv1.EventConfig]{Items: []*eventv1.EventConfig{}}, nil).Maybe()
		stores.EventConfigStore = eventConfigMock
	}
}

var _ = BeforeEach(func() {
	mockFileManager = filefake.NewMockFileManager(GinkgoT())
	file.GetFileManager = func() api.FileManager {
		return mockFileManager
	}
})

var _ = BeforeSuite(func() {
	ctx, cancel = context.WithCancel(context.TODO())

	By("bootstrapping test environment")
	// Initialize the test environment
	// This is where you would set up any necessary test data or configurations
	// For example, you might want to create a mock store or set up a test database connection

	var cfg *rest.Config
	if !mockObjectStore {
		cfg = kconfig.GetConfigOrDie()
	}
	InitOrDie(ctx, cfg)

	app = newTestApp(config.DefaultConfig())
})

// newTestApp builds the rover-server Fiber app on top of the shared mocked stores.
func newTestApp(cfg *config.ServerConfig) *fiber.App {
	// TODO Add more tests with teamToken in apispecification, eventspecification, rover
	// Can be done once the issue with the team token is fixed in common-server
	app := cserver.NewApp()

	// Create a new server
	s := server.Server{
		Config:              cfg,
		Log:                 log.Log,
		ApiSpecifications:   NewApiSpecificationController(stores, oaslint.NewLinter(config.OasLintingConfig{})),
		Rovers:              NewRoverController(stores),
		Roadmaps:            NewRoadmapController(stores),
		EventSpecifications: NewEventSpecificationController(stores),
		FileSpecifications:  NewFileSpecificationController(stores),
		ApiChangelogs:       NewApiChangelogController(stores),
		Resources:           NewResourcesController(stores),
	}

	// Install the mock-JWT security family on the app and register routes with
	// its per-route guard, mirroring the production MultiServer wiring so the
	// scope-based access checks these specs assert stay exercised.
	fam := cserver.JWTFamily(security.SecurityOpts{
		Mode: security.ModeMock,
		Log:  log.Log,
		BusinessContextOpts: []security.Option[*security.BusinessContextOpts]{
			security.WithDefaultScope("tardis:team:all"),
			security.WithScopePrefix("tardis:"),
			security.WithLog(log.Log),
		},
		CheckAccessOpts: []security.Option[*security.CheckAccessOpts]{
			security.WithPathParamKey("resourceId"),
			security.WithTemplates(server.SecurityTemplates),
		},
	})
	guard := fam(app)

	s.RegisterRoutes(app, guard)
	return app
}

var _ = AfterSuite(func() {
	By("tearing down the test environment")
	cancel()
})

func ExecuteRequest(request *http.Request, bearerToken string) (*http.Response, error) {
	return ExecuteRequestWithToken(request, bearerToken)
}

func ExecuteRequestWithToken(request *http.Request, bearerToken string) (*http.Response, error) {
	return executeRequestOn(app, request, bearerToken)
}

func executeRequestOn(app *fiber.App, request *http.Request, bearerToken string) (*http.Response, error) {
	request.Header.Set("Authorization", "Bearer "+bearerToken)
	request.Header.Set("Content-Type", "application/json")
	return app.Test(request, -1)
}

func ExpectStatus(response *http.Response, err error, statusCode int, contentType string) {
	expectNoError(err)
	expectResponseWithStatus(response, statusCode, contentType)
}

func ExpectStatusWithBody(response *http.Response, err error, statusCode int, contentType string, matchers ...match.JSONMatcher) {
	ExpectStatus(response, err, statusCode, contentType)
	expectResponseWithBody(response, matchers...)
}

func ExpectStatusNotImplemented(response *http.Response, err error) {
	expectNoError(err)
	expectResponseWithStatus(response, http.StatusNotImplemented, "application/problem+json")
}

func ExpectStatusOk(response *http.Response, err error, matchers ...match.JSONMatcher) {
	expectNoError(err)
	expectResponseWithStatus(response, http.StatusOK, "application/json")
	if response.Request.URL.Path == "/resources" && response.Request.URL.Query().Get("team") != "nohyper" {
		oldPaths := []string{
			"/rovers/rover-local-sub",
			"/apispecifications/eni-distr-v1",
			"/eventspecifications/tardis-horizon-demo-cetus-v1",
			"/filespecifications/demo-invoices-v1",
			"/apiroadmaps/eni-test-api",
			"/apichangelogs/eni-test-api",
		}
		for i, oldPath := range oldPaths {
			matchers = append(matchers, match.Custom(fmt.Sprintf("items.%d.path", i), func(any) (any, error) { return oldPath, nil }))
		}
	}
	expectResponseWithBody(response, matchers...)
}

func expectNoError(err error) {
	Expect(err).To(BeNil())
	Expect(err).ToNot(HaveOccurred())
}

func expectResponseWithStatus(response *http.Response, statusCode int, contentType string) {
	Expect(response).ToNot(BeNil())
	Expect(response.StatusCode).To(Equal(statusCode))
	Expect(response.Header.Get("Content-Type")).To(Equal(contentType))
}

func expectResponseWithBody(response *http.Response, matchers ...match.JSONMatcher) {
	b, err := io.ReadAll(response.Body)
	Expect(err).ToNot(HaveOccurred())
	snaps.MatchJSON(GinkgoT(), string(b), matchers...)
}
