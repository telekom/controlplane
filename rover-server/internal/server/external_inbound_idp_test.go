// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/go-logr/logr"
	"github.com/gofiber/fiber/v2"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cserver "github.com/telekom/controlplane/common-server/pkg/server"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	"k8s.io/utils/ptr"

	"github.com/telekom/controlplane/rover-server/internal/api"
	"github.com/telekom/controlplane/rover-server/internal/config"
	"github.com/telekom/controlplane/rover-server/internal/mapper"
	roverin "github.com/telekom/controlplane/rover-server/internal/mapper/rover/in"
)

type capturingRovers struct {
	pagingRovers
	lastCreate   *api.RoverCreateRequest
	lastUpdateID string
	lastUpdate   *api.RoverUpdateRequest
}

func (c *capturingRovers) Create(_ context.Context, req api.RoverCreateRequest) (api.RoverResponse, error) {
	copied := req
	c.lastCreate = &copied
	return api.RoverResponse{}, nil
}

func (c *capturingRovers) Update(_ context.Context, resourceId string, req api.RoverUpdateRequest) (api.RoverResponse, error) {
	copied := req
	c.lastUpdateID = resourceId
	c.lastUpdate = &copied
	return api.RoverResponse{}, nil
}

func newOpenAPIValidatedRoverApp(rovers RoverController) *fiber.App {
	app := fiber.New(fiber.Config{
		ErrorHandler: cserver.ReturnWithError,
	})
	s := &Server{
		Config: config.DefaultConfig(),
		Log:    logr.Discard(),
		Rovers: rovers,
	}
	s.RegisterRoutes(app, nil)
	return app
}

func postRover(app *fiber.App, body string) (int, string) {
	req := httptest.NewRequest(http.MethodPost, "/rovers", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	Expect(err).NotTo(HaveOccurred())
	defer func() {
		Expect(resp.Body.Close()).To(Succeed())
	}()
	raw, err := io.ReadAll(resp.Body)
	Expect(err).NotTo(HaveOccurred())
	return resp.StatusCode, string(raw)
}

func putRover(app *fiber.App, resourceID, body string) (int, string) {
	req := httptest.NewRequest(http.MethodPut, "/rovers/"+resourceID, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	Expect(err).NotTo(HaveOccurred())
	defer func() {
		Expect(resp.Body.Close()).To(Succeed())
	}()
	raw, err := io.ReadAll(resp.Body)
	Expect(err).NotTo(HaveOccurred())
	return resp.StatusCode, string(raw)
}

func mapCreateRequest(req *api.RoverCreateRequest) *roverv1.Rover {
	mapped := &roverv1.Rover{}
	Expect(roverin.MapRover(&api.Rover{
		Zone:          req.Zone,
		Exposures:     req.Exposures,
		Subscriptions: req.Subscriptions,
	}, mapped)).To(Succeed())
	return mapped
}

func mapUpdateRequest(req *api.RoverUpdateRequest, name string) *roverv1.Rover {
	mapped, err := roverin.MapRequest(req, mapper.ResourceIdInfo{
		Environment: "test",
		Namespace:   "group--team",
		Name:        name,
	})
	Expect(err).NotTo(HaveOccurred())
	return mapped
}

var _ = Describe("External inbound identity providers OpenAPI validation", func() {
	var (
		rovers *capturingRovers
		app    *fiber.App
	)

	BeforeEach(func() {
		rovers = &capturingRovers{}
		app = newOpenAPIValidatedRoverApp(rovers)
	})

	It("accepts standalone security.externalInboundIdentityProviders on an API subscription without security.type", func() {
		body := `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"security": {
					"externalInboundIdentityProviders": [
						{"name": "partner-a", "clientId": "partner-client-1"}
					]
				}
			}]
		}`

		status, respBody := postRover(app, body)
		Expect(status).To(Equal(http.StatusAccepted), respBody)
		Expect(rovers.lastCreate).NotTo(BeNil())

		mapped := mapCreateRequest(rovers.lastCreate)
		Expect(mapped.Spec.Subscriptions).To(HaveLen(1))
		Expect(mapped.Spec.Subscriptions[0].Api).NotTo(BeNil())
		Expect(mapped.Spec.Subscriptions[0].Api.Security).To(Equal(&roverv1.SubscriberSecurity{
			ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
				{Name: "partner-a", ClientId: "partner-client-1"},
			},
		}))
	})

	It("accepts standalone security.externalInboundIdentityProviders on an API exposure without security.type", func() {
		body := `{
			"name": "provider-app",
			"zone": "zone-a",
			"exposures": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"upstream": "https://upstream.example.com",
				"visibility": "ZONE",
				"approval": "AUTO",
				"security": {
					"externalInboundIdentityProviders": {
						"allowed": true
					}
				}
			}]
		}`

		status, respBody := postRover(app, body)
		Expect(status).To(Equal(http.StatusAccepted), respBody)
		Expect(rovers.lastCreate).NotTo(BeNil())

		mapped := mapCreateRequest(rovers.lastCreate)
		Expect(mapped.Spec.Exposures).To(HaveLen(1))
		Expect(mapped.Spec.Exposures[0].Api).NotTo(BeNil())
		Expect(mapped.Spec.Exposures[0].Api.Security).To(Equal(&roverv1.Security{
			ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
				Allowed: ptr.To(true),
			},
		}))
	})

	It("accepts externalInboundIdentityProviders combined with outbound oauth2 on exposures and subscriptions", func() {
		body := `{
			"name": "combined-app",
			"zone": "zone-a",
			"exposures": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"upstream": "https://upstream.example.com",
				"visibility": "ZONE",
				"approval": "AUTO",
				"security": {
					"type": "oauth2",
					"scopes": ["orders.read"],
					"externalInboundIdentityProviders": {
						"allowed": true
					}
				}
			}],
			"subscriptions": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"security": {
					"type": "oauth2",
					"scopes": ["orders.read"],
					"externalInboundIdentityProviders": [
						{"name": "partner-a", "clientId": "partner-client-1"}
					]
				}
			}]
		}`

		status, respBody := postRover(app, body)
		Expect(status).To(Equal(http.StatusAccepted), respBody)
		Expect(rovers.lastCreate).NotTo(BeNil())

		mapped := mapCreateRequest(rovers.lastCreate)
		Expect(mapped.Spec.Exposures[0].Api.Security).To(Equal(&roverv1.Security{
			M2M: &roverv1.Machine2MachineAuthentication{
				Scopes: []string{"orders.read"},
			},
			ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
				Allowed: ptr.To(true),
			},
		}))
		Expect(mapped.Spec.Subscriptions[0].Api.Security).To(Equal(&roverv1.SubscriberSecurity{
			M2M: &roverv1.SubscriberMachine2MachineAuthentication{
				Scopes: []string{"orders.read"},
			},
			ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
				{Name: "partner-a", ClientId: "partner-client-1"},
			},
		}))
	})

	DescribeTable("rejects invalid security payloads at the OpenAPI validator",
		func(body string, expectedSubstring string) {
			status, respBody := postRover(app, body)
			Expect(status).To(Equal(http.StatusBadRequest), respBody)
			Expect(respBody).To(ContainSubstring(expectedSubstring))
			Expect(rovers.lastCreate).To(BeNil())
		},
		Entry("subscription entry without clientId", `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"security": {
					"externalInboundIdentityProviders": [
						{"name": "partner-a"}
					]
				}
			}]
		}`, "clientId"),
		Entry("subscription entry without name", `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"security": {
					"externalInboundIdentityProviders": [
						{"clientId": "partner-client-1"}
					]
				}
			}]
		}`, "name"),
		Entry("empty security object on subscription", `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"security": {}
			}]
		}`, "security"),
		Entry("unknown security type with externalInboundIdentityProviders", `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"security": {
					"type": "unknown",
					"externalInboundIdentityProviders": [
						{"name": "partner-a", "clientId": "partner-client-1"}
					]
				}
			}]
		}`, "security"),
		Entry("standalone externalInboundIdentityProviders with outbound scopes on API exposure", `{
			"name": "provider-app",
			"zone": "zone-a",
			"exposures": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"upstream": "https://upstream.example.com",
				"visibility": "ZONE",
				"approval": "AUTO",
				"security": {
					"scopes": ["orders.read"],
					"externalInboundIdentityProviders": {
						"allowed": true
					}
				}
			}]
		}`, "security"),
		Entry("standalone externalInboundIdentityProviders with outbound scopes on API subscription", `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "api",
				"basePath": "/partner/orders/v1",
				"security": {
					"scopes": ["orders.read"],
					"externalInboundIdentityProviders": [
						{"name": "partner-a", "clientId": "partner-client-1"}
					]
				}
			}]
		}`, "security"),
		Entry("standalone externalInboundIdentityProviders on AI subscription", `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "ai",
				"basePath": "/mcp/assistant",
				"security": {
					"externalInboundIdentityProviders": [
						{"name": "partner-a", "clientId": "partner-client-1"}
					]
				}
			}]
		}`, "security"),
		Entry("oauth2 with externalInboundIdentityProviders on AI exposure", `{
			"name": "provider-app",
			"zone": "zone-a",
			"exposures": [{
				"type": "ai",
				"basePath": "/mcp/assistant",
				"upstream": "https://assistant.example.com",
				"variant": "MCP",
				"visibility": "ZONE",
				"approval": "AUTO",
				"security": {
					"type": "oauth2",
					"scopes": ["mcp.read"],
					"externalInboundIdentityProviders": {
						"allowed": true
					}
				}
			}]
		}`, "security"),
		Entry("basicAuth with externalInboundIdentityProviders on AI exposure", `{
			"name": "provider-app",
			"zone": "zone-a",
			"exposures": [{
				"type": "ai",
				"basePath": "/mcp/assistant",
				"upstream": "https://assistant.example.com",
				"variant": "MCP",
				"visibility": "ZONE",
				"approval": "AUTO",
				"security": {
					"type": "basicAuth",
					"username": "user",
					"password": "secret",
					"externalInboundIdentityProviders": {
						"allowed": true
					}
				}
			}]
		}`, "security"),
		Entry("oauth2 with externalInboundIdentityProviders on AI subscription", `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "ai",
				"basePath": "/mcp/assistant",
				"security": {
					"type": "oauth2",
					"scopes": ["mcp.read"],
					"externalInboundIdentityProviders": [
						{"name": "partner-a", "clientId": "partner-client-1"}
					]
				}
			}]
		}`, "security"),
		Entry("basicAuth with externalInboundIdentityProviders on AI subscription", `{
			"name": "consumer-app",
			"zone": "zone-a",
			"subscriptions": [{
				"type": "ai",
				"basePath": "/mcp/assistant",
				"security": {
					"type": "basicAuth",
					"username": "user",
					"password": "secret",
					"externalInboundIdentityProviders": [
						{"name": "partner-a", "clientId": "partner-client-1"}
					]
				}
			}]
		}`, "security"),
	)

	Context("PUT /rovers/:resourceId (apply path)", func() {
		const resourceID = "group--team--my-app"

		DescribeTable("accepts valid security updates and preserves them through MapRequest",
			func(body string, expectedExpSec *roverv1.Security, expectedSubSec *roverv1.SubscriberSecurity) {
				status, respBody := putRover(app, resourceID, body)
				Expect(status).To(Equal(http.StatusAccepted), respBody)
				Expect(rovers.lastUpdateID).To(Equal(resourceID))
				Expect(rovers.lastUpdate).NotTo(BeNil())

				mapped := mapUpdateRequest(rovers.lastUpdate, "my-app")
				if expectedExpSec != nil {
					Expect(mapped.Spec.Exposures).To(HaveLen(1))
					Expect(mapped.Spec.Exposures[0].Api).NotTo(BeNil())
					Expect(mapped.Spec.Exposures[0].Api.Security).To(Equal(expectedExpSec))
				}
				if expectedSubSec != nil {
					Expect(mapped.Spec.Subscriptions).To(HaveLen(1))
					Expect(mapped.Spec.Subscriptions[0].Api).NotTo(BeNil())
					Expect(mapped.Spec.Subscriptions[0].Api.Security).To(Equal(expectedSubSec))
				}
			},
			Entry("standalone externalInboundIdentityProviders on exposure and subscription", `{
				"zone": "zone-a",
				"exposures": [{
					"type": "api",
					"basePath": "/partner/orders/v1",
					"upstream": "https://upstream.example.com",
					"visibility": "ZONE",
					"approval": "AUTO",
					"security": {
						"externalInboundIdentityProviders": {
							"allowed": true
						}
					}
				}],
				"subscriptions": [{
					"type": "api",
					"basePath": "/partner/orders/v1",
					"security": {
						"externalInboundIdentityProviders": [
							{"name": "partner-a", "clientId": "partner-client-1"}
						]
					}
				}]
			}`,
				&roverv1.Security{
					ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
						Allowed: ptr.To(true),
					},
				},
				&roverv1.SubscriberSecurity{
					ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
						{Name: "partner-a", ClientId: "partner-client-1"},
					},
				},
			),
			Entry("combined oauth2 and externalInboundIdentityProviders on exposure and subscription", `{
				"zone": "zone-a",
				"exposures": [{
					"type": "api",
					"basePath": "/partner/orders/v1",
					"upstream": "https://upstream.example.com",
					"visibility": "ZONE",
					"approval": "AUTO",
					"security": {
						"type": "oauth2",
						"scopes": ["orders.read"],
						"externalInboundIdentityProviders": {
							"allowed": false
						}
					}
				}],
				"subscriptions": [{
					"type": "api",
					"basePath": "/partner/orders/v1",
					"security": {
						"type": "oauth2",
						"scopes": ["orders.read"],
						"externalInboundIdentityProviders": [
							{"name": "partner-a", "clientId": "partner-client-1"}
						]
					}
				}]
			}`,
				&roverv1.Security{
					M2M: &roverv1.Machine2MachineAuthentication{
						Scopes: []string{"orders.read"},
					},
					ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
						Allowed: ptr.To(false),
					},
				},
				&roverv1.SubscriberSecurity{
					M2M: &roverv1.SubscriberMachine2MachineAuthentication{
						Scopes: []string{"orders.read"},
					},
					ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
						{Name: "partner-a", ClientId: "partner-client-1"},
					},
				},
			),
		)

		DescribeTable("rejects invalid security payloads on PUT",
			func(body string, expectedSubstring string) {
				status, respBody := putRover(app, resourceID, body)
				Expect(status).To(Equal(http.StatusBadRequest), respBody)
				Expect(respBody).To(ContainSubstring(expectedSubstring))
				Expect(rovers.lastUpdate).To(BeNil())
			},
			Entry("standalone outbound scopes without security.type on API exposure", `{
				"zone": "zone-a",
				"exposures": [{
					"type": "api",
					"basePath": "/partner/orders/v1",
					"upstream": "https://upstream.example.com",
					"visibility": "ZONE",
					"approval": "AUTO",
					"security": {
						"scopes": ["orders.read"],
						"externalInboundIdentityProviders": {
							"allowed": true
						}
					}
				}]
			}`, "security"),
			Entry("standalone outbound scopes without security.type on API subscription", `{
				"zone": "zone-a",
				"subscriptions": [{
					"type": "api",
					"basePath": "/partner/orders/v1",
					"security": {
						"scopes": ["orders.read"],
						"externalInboundIdentityProviders": [
							{"name": "partner-a", "clientId": "partner-client-1"}
						]
					}
				}]
			}`, "security"),
			Entry("oauth2 with externalInboundIdentityProviders on AI exposure", `{
				"zone": "zone-a",
				"exposures": [{
					"type": "ai",
					"basePath": "/mcp/assistant",
					"upstream": "https://assistant.example.com",
					"variant": "MCP",
					"visibility": "ZONE",
					"approval": "AUTO",
					"security": {
						"type": "oauth2",
						"scopes": ["mcp.read"],
						"externalInboundIdentityProviders": {
							"allowed": true
						}
					}
				}]
			}`, "security"),
			Entry("unknown field inside exposure externalInboundIdentityProviders", `{
				"zone": "zone-a",
				"exposures": [{
					"type": "api",
					"basePath": "/partner/orders/v1",
					"upstream": "https://upstream.example.com",
					"visibility": "ZONE",
					"approval": "AUTO",
					"security": {
						"externalInboundIdentityProviders": {
							"allowed": true,
							"extra": true
						}
					}
				}]
			}`, "exposures[0].security.externalInboundIdentityProviders.extra"),
			Entry("unknown field inside subscription externalInboundIdentityProviders entry", `{
				"zone": "zone-a",
				"subscriptions": [{
					"type": "api",
					"basePath": "/partner/orders/v1",
					"security": {
						"externalInboundIdentityProviders": [
							{"name": "partner-a", "clientId": "partner-client-1", "extra": true}
						]
					}
				}]
			}`, "subscriptions[0].security.externalInboundIdentityProviders[0].extra"),
		)

		Context("when rejectUnknownFields is disabled", func() {
			var permissiveApp *fiber.App

			BeforeEach(func() {
				cfg := config.DefaultConfig()
				cfg.RequestValidation.RejectUnknownFields = false
				permissiveApp = fiber.New(fiber.Config{ErrorHandler: cserver.ReturnWithError})
				(&Server{
					Config: cfg,
					Log:    logr.Discard(),
					Rovers: rovers,
				}).RegisterRoutes(permissiveApp, nil)
			})

			It("accepts combined oauth2 and externalInboundIdentityProviders", func() {
				status, respBody := putRover(permissiveApp, resourceID, `{
					"zone": "zone-a",
					"exposures": [{
						"type": "api",
						"basePath": "/partner/orders/v1",
						"upstream": "https://upstream.example.com",
						"visibility": "ZONE",
						"approval": "AUTO",
						"security": {
							"type": "oauth2",
							"scopes": ["orders.read"],
							"externalInboundIdentityProviders": {
								"allowed": true
							}
						}
					}],
					"subscriptions": [{
						"type": "api",
						"basePath": "/partner/orders/v1",
						"security": {
							"type": "oauth2",
							"scopes": ["orders.read"],
							"externalInboundIdentityProviders": [
								{"name": "partner-a", "clientId": "partner-client-1"}
							]
						}
					}]
				}`)
				Expect(status).To(Equal(http.StatusAccepted), respBody)
				Expect(rovers.lastUpdate).NotTo(BeNil())
			})

			DescribeTable("rejects outbound security fields without security.type alongside externalInboundIdentityProviders",
				func(body string, expectedSubstring string) {
					status, respBody := putRover(permissiveApp, resourceID, body)
					Expect(status).To(Equal(http.StatusBadRequest), respBody)
					Expect(respBody).To(ContainSubstring(expectedSubstring))
					Expect(rovers.lastUpdate).To(BeNil())
				},
				Entry("exposure with scopes and no type", `{
					"zone": "zone-a",
					"exposures": [{
						"type": "api",
						"basePath": "/partner/orders/v1",
						"upstream": "https://upstream.example.com",
						"visibility": "ZONE",
						"approval": "AUTO",
						"security": {
							"scopes": ["orders.read"],
							"externalInboundIdentityProviders": {
								"allowed": true
							}
						}
					}]
				}`, "exposures[0].security"),
				Entry("exposure with basicAuth username/password and no type", `{
					"zone": "zone-a",
					"exposures": [{
						"type": "api",
						"basePath": "/partner/orders/v1",
						"upstream": "https://upstream.example.com",
						"visibility": "ZONE",
						"approval": "AUTO",
						"security": {
							"username": "user",
							"password": "secret",
							"externalInboundIdentityProviders": {
								"allowed": true
							}
						}
					}]
				}`, "exposures[0].security"),
				Entry("subscription with scopes and no type", `{
					"zone": "zone-a",
					"subscriptions": [{
						"type": "api",
						"basePath": "/partner/orders/v1",
						"security": {
							"scopes": ["orders.read"],
							"externalInboundIdentityProviders": [
								{"name": "partner-a", "clientId": "partner-client-1"}
							]
						}
					}]
				}`, "subscriptions[0].security"),
				Entry("subscription with tokenEndpoint and no type", `{
					"zone": "zone-a",
					"subscriptions": [{
						"type": "api",
						"basePath": "/partner/orders/v1",
						"security": {
							"tokenEndpoint": "https://idp.example.com/token",
							"externalInboundIdentityProviders": [
								{"name": "partner-a", "clientId": "partner-client-1"}
							]
						}
					}]
				}`, "subscriptions[0].security"),
			)
		})
	})
})
