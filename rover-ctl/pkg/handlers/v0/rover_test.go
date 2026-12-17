// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v0_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing/iotest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
	"github.com/telekom/controlplane/rover-ctl/pkg/config"
	"github.com/telekom/controlplane/rover-ctl/pkg/handlers/common"
	v0 "github.com/telekom/controlplane/rover-ctl/pkg/handlers/v0"
	"github.com/telekom/controlplane/rover-ctl/pkg/types"
	"github.com/telekom/controlplane/rover-ctl/test/mocks"
)

var _ = Describe("Rover Handler", func() {
	var (
		mockClient         *mocks.MockHttpDoer
		originalHttpClient func(ctx context.Context, tokenUrl, clientId, clientSecret string) common.HttpDoer
		testCtx            context.Context
	)

	BeforeEach(func() {
		// Save the original HTTP client function
		originalHttpClient = common.NewAuthorizedHttpClient

		// Create a mock client
		mockClient = mocks.NewMockHttpDoer(GinkgoT())

		// Override the HTTP client function
		common.NewAuthorizedHttpClient = func(ctx context.Context, tokenUrl, clientId, clientSecret string) common.HttpDoer {
			return mockClient
		}

		// Create a test context with token
		token := &config.Token{
			ClientId:     "test-client",
			ClientSecret: "test-secret",
			TokenUrl:     "https://example.com/token",
			ServerUrl:    "https://api.example.com",
			Group:        "test-group",
			Team:         "test-team",
		}
		testCtx = config.NewContext(context.Background(), token)
	})

	AfterEach(func() {
		// Restore the original HTTP client function
		common.NewAuthorizedHttpClient = originalHttpClient
	})

	Describe("NewRoverHandlerInstance", func() {
		It("should return a properly configured handler", func() {
			// Create a rover handler
			handler := v0.NewRoverHandlerInstance()

			// Verify the handler properties
			Expect(handler).NotTo(BeNil())
			Expect(handler.BaseHandler).NotTo(BeNil())

			// Verify API values
			baseHandler := handler.BaseHandler
			Expect(baseHandler.APIVersion).To(Equal("tcp.ei.telekom.de/v1"))
			Expect(baseHandler.Kind).To(Equal("Rover"))
			Expect(baseHandler.Resource).To(Equal("rovers"))
			Expect(baseHandler.Priority()).To(Equal(100))

			// Verify info is supported
			Expect(baseHandler.SupportsInfo).To(BeTrue())
		})
	})

	Describe("PatchRoverRequest", func() {
		Context("when processing valid rover spec", func() {
			It("should handle empty exposures", func() {
				// Create a test object with empty exposures
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"exposures": nil,
						},
					},
				}

				// Apply patch
				err := v0.PatchRoverRequest(context.Background(), obj)

				// Verify no error
				Expect(err).NotTo(HaveOccurred())

				// Verify exposures field was removed
				content := obj.GetContent()
				spec, _ := content["spec"].(map[string]any)
				Expect(spec).NotTo(HaveKey("exposures"))
			})

			It("should handle empty subscriptions", func() {
				// Create a test object with empty subscriptions
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"subscriptions": nil,
						},
					},
				}

				// Apply patch
				err := v0.PatchRoverRequest(context.Background(), obj)

				// Verify no error
				Expect(err).NotTo(HaveOccurred())

				// Verify subscriptions field was removed
				content := obj.GetContent()
				spec, _ := content["spec"].(map[string]any)
				Expect(spec).NotTo(HaveKey("subscriptions"))
			})

			It("should patch API exposures", func() {
				// Create a test object with API exposures
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"exposures": []any{
								map[string]any{
									"basePath": "/api/v1",
									"security": map[string]any{
										"oauth2": map[string]any{
											"tokenEndpoint": "https://example.com/token",
										},
									},
								},
							},
						},
					},
				}

				// Apply patch
				err := v0.PatchRoverRequest(context.Background(), obj)

				// Verify no error
				Expect(err).NotTo(HaveOccurred())

				// Verify exposures were patched
				content := obj.GetContent()
				Expect(content).To(HaveKey("exposures"))

				exposures := content["exposures"].([]map[string]any)
				Expect(exposures).To(HaveLen(1))

				// Verify type was added
				exposure := exposures[0]
				Expect(exposure).To(HaveKeyWithValue("type", "api"))

				// Verify security type was added
				security := exposure["security"].(map[string]any)
				Expect(security).To(HaveKeyWithValue("type", "oauth2"))
			})

			It("should patch event exposures", func() {
				// Create a test object with event exposures
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"exposures": []any{
								map[string]any{
									"eventType": "test.event",
									"security": map[string]any{
										"basicAuth": map[string]any{
											"username": "testuser",
										},
									},
								},
							},
						},
					},
				}

				// Apply patch
				err := v0.PatchRoverRequest(context.Background(), obj)

				// Verify no error
				Expect(err).NotTo(HaveOccurred())

				// Verify exposures were patched
				content := obj.GetContent()
				Expect(content).To(HaveKey("exposures"))

				exposures := content["exposures"].([]map[string]any)
				Expect(exposures).To(HaveLen(1))

				// Verify type was added
				exposure := exposures[0]
				Expect(exposure).To(HaveKeyWithValue("type", "event"))

				// Verify security type was added
				security := exposure["security"].(map[string]any)
				Expect(security).To(HaveKeyWithValue("type", "basicAuth"))
			})

			It("should normalize an explicit exposure type to lowercase", func() {
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"exposures": []any{
								map[string]any{
									"type":     "AI",
									"basePath": "/mcp/assistant",
								},
							},
						},
					},
				}

				err := v0.PatchRoverRequest(context.Background(), obj)

				Expect(err).NotTo(HaveOccurred())
				exposures := obj.GetContent()["exposures"].([]map[string]any)
				Expect(exposures).To(HaveLen(1))
				Expect(exposures[0]).To(HaveKeyWithValue("type", "ai"))
			})

			It("should patch file exposures", func() {
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"exposures": []any{
								map[string]any{
									"fileType": "demo-sftp-spec-v1",
									"variant":  "sftp",
								},
							},
						},
					},
				}

				err := v0.PatchRoverRequest(context.Background(), obj)

				Expect(err).NotTo(HaveOccurred())

				content := obj.GetContent()
				Expect(content).To(HaveKey("exposures"))

				exposures := content["exposures"].([]map[string]any)
				Expect(exposures).To(HaveLen(1))

				exposure := exposures[0]
				Expect(exposure).To(HaveKeyWithValue("type", "file"))
			})
		})

		Context("when processing listeners and listenerSubscription", func() {
			It("should preserve listeners and listenerSubscription unchanged", func() {
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"listeners": []any{
								map[string]any{
									"consumer":    "eni--team--app",
									"provider":    "eni--other--svc",
									"apiBasePath": "/echo/v1",
									"requestFilter": map[string]any{
										"trigger": map[string]any{"method": "GET"},
										"payload": []any{"name"},
									},
									"responseFilter": map[string]any{
										"trigger": map[string]any{},
										"payload": []any{"status"},
									},
								},
							},
							"listenerSubscription": map[string]any{
								"deliveryType": "callback",
								"callback":     "https://example.com/events",
							},
						},
					},
				}

				err := v0.PatchRoverRequest(context.Background(), obj)
				Expect(err).NotTo(HaveOccurred())

				content := obj.GetContent()

				// Verify listeners passed through with all fields intact
				listeners, ok := content["listeners"].([]any)
				Expect(ok).To(BeTrue())
				Expect(listeners).To(HaveLen(1))

				listener := listeners[0].(map[string]any)
				Expect(listener["consumer"]).To(Equal("eni--team--app"))
				Expect(listener["provider"]).To(Equal("eni--other--svc"))
				Expect(listener["apiBasePath"]).To(Equal("/echo/v1"))
				Expect(listener).To(HaveKey("requestFilter"))
				Expect(listener).To(HaveKey("responseFilter"))

				// Verify listenerSubscription passed through unchanged
				sub, ok := content["listenerSubscription"].(map[string]any)
				Expect(ok).To(BeTrue())
				Expect(sub["deliveryType"]).To(Equal("callback"))
				Expect(sub["callback"]).To(Equal("https://example.com/events"))
			})

			It("should preserve listeners alongside exposures and subscriptions", func() {
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"exposures": []any{
								map[string]any{
									"basePath": "/api/v1",
								},
							},
							"subscriptions": []any{
								map[string]any{
									"eventType": "test.event",
								},
							},
							"listeners": []any{
								map[string]any{
									"consumer":    "eni--team--app",
									"provider":    "eni--other--svc",
									"apiBasePath": "/echo/v1",
								},
							},
							"listenerSubscription": map[string]any{
								"deliveryType": "server_sent_event",
							},
						},
					},
				}

				err := v0.PatchRoverRequest(context.Background(), obj)
				Expect(err).NotTo(HaveOccurred())

				content := obj.GetContent()

				// Exposures and subscriptions were patched (type added)
				exposures := content["exposures"].([]map[string]any)
				Expect(exposures[0]).To(HaveKeyWithValue("type", "api"))

				subscriptions := content["subscriptions"].([]map[string]any)
				Expect(subscriptions[0]).To(HaveKeyWithValue("type", "event"))

				// Listeners passed through unmodified
				listeners := content["listeners"].([]any)
				Expect(listeners).To(HaveLen(1))
				listener, ok := listeners[0].(map[string]any)
				Expect(ok).To(BeTrue(), "listeners[0] should be map[string]any")
				Expect(listener["consumer"]).To(Equal("eni--team--app"))
				Expect(listener).NotTo(HaveKey("type"))

				// listenerSubscription passed through unmodified
				sub := content["listenerSubscription"].(map[string]any)
				Expect(sub["deliveryType"]).To(Equal("server_sent_event"))
			})
		})

		Context("when processing invalid rover spec", func() {
			It("should return error for invalid spec", func() {
				// Create a test object with invalid spec
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": "not a map",
					},
				}

				// Apply patch
				err := v0.PatchRoverRequest(context.Background(), obj)

				// Verify error
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("invalid spec"))
			})

			It("should return error for invalid exposures format", func() {
				// Create a test object with invalid exposures
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"exposures": "not an array",
						},
					},
				}

				// Apply patch
				err := v0.PatchRoverRequest(context.Background(), obj)

				// Verify error
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("invalid exposures format"))
			})

			It("should return error for invalid subscriptions format", func() {
				// Create a test object with invalid subscriptions
				obj := &types.UnstructuredObject{
					Content: map[string]any{
						"spec": map[string]any{
							"subscriptions": "not an array",
						},
					},
				}

				// Apply patch
				err := v0.PatchRoverRequest(context.Background(), obj)

				// Verify error
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("invalid subscriptions format"))
			})
		})
	})

	Describe("PatchSubscriptions", func() {
		Context("when patching subscriptions", func() {
			It("should patch API subscriptions correctly", func() {
				// Create test subscriptions
				subscriptions := []any{
					map[string]any{
						"basePath": "/api/v1",
						"security": map[string]any{
							"oauth2": map[string]any{
								"tokenEndpoint": "https://example.com/token",
							},
						},
					},
				}

				// Patch the subscriptions
				result := v0.PatchSubscriptions(subscriptions)

				// Verify the results
				Expect(result).To(HaveLen(1))
				Expect(result[0]).To(HaveKeyWithValue("type", "api"))
				Expect(result[0]["security"]).To(HaveKeyWithValue("type", "oauth2"))
			})

			It("should normalize an explicit subscription type to lowercase", func() {
				subscriptions := []any{
					map[string]any{
						"type":     "AI",
						"basePath": "/mcp/assistant",
					},
				}

				result := v0.PatchSubscriptions(subscriptions)

				Expect(result).To(HaveLen(1))
				Expect(result[0]).To(HaveKeyWithValue("type", "ai"))
			})

			It("should patch event subscriptions correctly", func() {
				// Create test subscriptions
				subscriptions := []any{
					map[string]any{
						"eventType": "test.event",
						"security": map[string]any{
							"basicAuth": map[string]any{
								"username": "testuser",
							},
						},
					},
				}

				// Patch the subscriptions
				result := v0.PatchSubscriptions(subscriptions)

				// Verify the results
				Expect(result).To(HaveLen(1))
				Expect(result[0]).To(HaveKeyWithValue("type", "event"))
				Expect(result[0]["security"]).To(HaveKeyWithValue("type", "basicAuth"))
			})

			It("should patch file subscriptions correctly", func() {
				subscriptions := []any{
					map[string]any{
						"fileType": "demo-sftp-spec-v1",
						"variant":  "sftp",
					},
				}

				result := v0.PatchSubscriptions(subscriptions)

				Expect(result).To(HaveLen(1))
				Expect(result[0]).To(HaveKeyWithValue("type", "file"))
			})

			It("should handle nil subscriptions", func() {
				// Test with nil
				result := v0.PatchSubscriptions(nil)
				Expect(result).To(BeNil())
			})

			It("should handle empty subscriptions array", func() {
				// Test with empty array
				result := v0.PatchSubscriptions([]any{})
				Expect(result).To(BeNil())
			})

			It("should skip subscriptions that are not maps", func() {
				// Create test subscriptions with a non-map entry
				subscriptions := []any{
					"not a map",
					map[string]any{
						"eventType": "test.event",
					},
				}

				// Patch the subscriptions
				result := v0.PatchSubscriptions(subscriptions)

				// Verify the results - should only have the valid entry
				Expect(result).To(HaveLen(2))
				Expect(result[0]).To(BeNil())
				Expect(result[1]).To(HaveKeyWithValue("type", "event"))
			})
		})
	})

	Describe("PatchSecurity", func() {
		Context("when patching security objects", func() {
			It("should add oauth2 type", func() {
				security := map[string]any{
					"oauth2": map[string]any{
						"tokenEndpoint": "https://example.com/token",
					},
				}

				v0.PatchSecurity(security)

				Expect(security).To(HaveKeyWithValue("type", "oauth2"))
				Expect(security).To(HaveKeyWithValue("tokenEndpoint", "https://example.com/token"))
				Expect(security).NotTo(HaveKey("oauth2"))
			})

			It("should add basicAuth type", func() {
				security := map[string]any{
					"basicAuth": map[string]any{
						"username": "testuser",
					},
				}

				v0.PatchSecurity(security)

				Expect(security).To(HaveKeyWithValue("type", "basicAuth"))
				Expect(security).To(HaveKeyWithValue("username", "testuser"))
				Expect(security).NotTo(HaveKey("basicAuth"))
			})

			It("should handle nil security", func() {
				// Should not panic
				v0.PatchSecurity(nil)
			})

			It("should handle non-map security", func() {
				// Should not panic
				v0.PatchSecurity("not a map")
			})

			DescribeTable("should preserve standalone externalInboundIdentityProviders without adding type",
				func(value any) {
					security := map[string]any{
						"externalInboundIdentityProviders": value,
					}

					v0.PatchSecurity(security)

					Expect(security).NotTo(HaveKey("type"))
					Expect(security).To(HaveKeyWithValue("externalInboundIdentityProviders", value))
				},
				Entry("on exposures", map[string]any{
					"allowed": true,
				}),
				Entry("on subscriptions", []any{
					map[string]any{
						"name":     "partner-a",
						"clientId": "partner-client-1",
					},
				}),
			)

			It("should preserve externalInboundIdentityProviders when flattening oauth2 shorthand", func() {
				providers := []any{
					map[string]any{
						"name":     "partner-a",
						"clientId": "partner-client-1",
					},
				}
				security := map[string]any{
					"oauth2": map[string]any{
						"scopes": []any{"read"},
					},
					"externalInboundIdentityProviders": providers,
				}

				v0.PatchSecurity(security)

				Expect(security).To(HaveKeyWithValue("type", "oauth2"))
				Expect(security).To(HaveKeyWithValue("scopes", []any{"read"}))
				Expect(security).To(HaveKeyWithValue("externalInboundIdentityProviders", providers))
				Expect(security).NotTo(HaveKey("oauth2"))
			})

			It("should preserve externalInboundIdentityProviders when flattening basicAuth shorthand", func() {
				security := map[string]any{
					"basicAuth": map[string]any{
						"username": "testuser",
						"password": "testpassword",
					},
					"externalInboundIdentityProviders": map[string]any{
						"allowed": true,
					},
				}

				v0.PatchSecurity(security)

				Expect(security).To(HaveKeyWithValue("type", "basicAuth"))
				Expect(security).To(HaveKeyWithValue("username", "testuser"))
				Expect(security).To(HaveKeyWithValue("password", "testpassword"))
				Expect(security).To(HaveKeyWithValue("externalInboundIdentityProviders", map[string]any{
					"allowed": true,
				}))
				Expect(security).NotTo(HaveKey("basicAuth"))
			})

			It("should keep explicit type and externalInboundIdentityProviders untouched", func() {
				providers := []any{
					map[string]any{
						"name":     "partner-a",
						"clientId": "partner-client-1",
					},
				}
				security := map[string]any{
					"type":                             "oauth2",
					"scopes":                           []any{"read"},
					"externalInboundIdentityProviders": providers,
				}

				v0.PatchSecurity(security)

				Expect(security).To(HaveKeyWithValue("type", "oauth2"))
				Expect(security).To(HaveKeyWithValue("scopes", []any{"read"}))
				Expect(security).To(HaveKeyWithValue("externalInboundIdentityProviders", providers))
			})
		})
	})

	Describe("PatchAuthentication", func() {
		It("should pass through 'basic' as-is in authentication.clientAuthMethod", func() {
			obj := &types.UnstructuredObject{
				Content: map[string]any{
					"spec": map[string]any{
						"authentication": map[string]any{
							"m2m": map[string]any{
								"clientAuthMethod": "basic",
							},
						},
					},
				},
			}

			err := v0.PatchRoverRequest(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())

			content := obj.GetContent()
			auth, ok := content["authentication"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(auth["clientAuthMethod"]).To(Equal("basic"))
		})

		It("should pass through 'body' as-is in authentication.clientAuthMethod", func() {
			obj := &types.UnstructuredObject{
				Content: map[string]any{
					"spec": map[string]any{
						"authentication": map[string]any{
							"m2m": map[string]any{
								"clientAuthMethod": "body",
							},
						},
					},
				},
			}

			err := v0.PatchRoverRequest(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())

			content := obj.GetContent()
			auth, ok := content["authentication"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(auth["clientAuthMethod"]).To(Equal("body"))
		})

		It("should pass through 'BODY' as-is in authentication.clientAuthMethod", func() {
			obj := &types.UnstructuredObject{
				Content: map[string]any{
					"spec": map[string]any{
						"authentication": map[string]any{
							"m2m": map[string]any{
								"clientAuthMethod": "BODY",
							},
						},
					},
				},
			}

			err := v0.PatchRoverRequest(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())

			content := obj.GetContent()
			auth, ok := content["authentication"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(auth["clientAuthMethod"]).To(Equal("BODY"))
		})

		It("should not add authentication when it is missing", func() {
			obj := &types.UnstructuredObject{
				Content: map[string]any{
					"spec": map[string]any{},
				},
			}

			err := v0.PatchRoverRequest(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())

			content := obj.GetContent()
			Expect(content).NotTo(HaveKey("authentication"))
		})

		It("should leave authentication untouched when clientAuthMethod has invalid value", func() {
			obj := &types.UnstructuredObject{
				Content: map[string]any{
					"spec": map[string]any{
						"authentication": map[string]any{
							"m2m": map[string]any{
								"clientAuthMethod": "invalid",
							},
						},
					},
				},
			}

			err := v0.PatchRoverRequest(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())

			content := obj.GetContent()
			auth, ok := content["authentication"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(auth["clientAuthMethod"]).To(Equal("invalid"))
		})

		It("should leave authentication untouched when format is not a map", func() {
			obj := &types.UnstructuredObject{
				Content: map[string]any{
					"spec": map[string]any{
						"authentication": "not a map",
					},
				},
			}

			err := v0.PatchRoverRequest(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())

			content := obj.GetContent()
			Expect(content).To(HaveKey("authentication"))
		})

		It("should leave authentication untouched when already in rover-server format", func() {
			obj := &types.UnstructuredObject{
				Content: map[string]any{
					"spec": map[string]any{
						"authentication": map[string]any{
							"clientAuthMethod": "BASIC",
						},
					},
				},
			}

			err := v0.PatchRoverRequest(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())

			content := obj.GetContent()
			auth, ok := content["authentication"].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(auth["clientAuthMethod"]).To(Equal("BASIC"))
		})
	})

	Describe("GetSecretRotationStatus", func() {
		It("should not expose undecodable response content", func() {
			readErr := errors.New("SYNTHETIC-SECRET-MARKER-read-error")
			mockClient.EXPECT().Do(mock.AnythingOfType("*http.Request")).Return(&http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(iotest.ErrReader(readErr)),
				Header:     make(http.Header),
			}, nil)

			handler := v0.NewRoverHandlerInstance()
			handler.Setup(testCtx)

			_, err := handler.GetSecretRotationStatus(testCtx, "my-rover")

			var decodeErr *common.ResponseDecodeError
			Expect(errors.As(err, &decodeErr)).To(BeTrue())
			Expect(errors.Is(err, readErr)).To(BeTrue())
			var out bytes.Buffer
			common.PrintTextTo(err, &out)
			common.PrintJsonTo(err, &out)
			Expect(out.String() + err.Error()).NotTo(ContainSubstring("SYNTHETIC-SECRET-MARKER"))
		})
	})

	Describe("ResetSecret", func() {
		It("should send a reset secret request and return converged status", func() {
			callCount := 0
			// Configure mock to handle PATCH (reset) then GET (status poll)
			mockClient.EXPECT().Do(mock.AnythingOfType("*http.Request")).RunAndReturn(func(req *http.Request) (*http.Response, error) {
				callCount++
				if callCount == 1 {
					// First call: PATCH to trigger rotation
					Expect(req.Method).To(Equal(http.MethodPatch))
					Expect(req.URL.String()).To(Equal("https://api.example.com/rovers/test-group--test-team--test-rover/secret"))

					responseBody := `{"clientId":"new-client-id","message":"Secret rotation initiated"}`
					return &http.Response{
						StatusCode: http.StatusAccepted,
						Body:       io.NopCloser(strings.NewReader(responseBody)),
						Header:     make(http.Header),
					}, nil
				}
				// Second call: GET status — return converged
				Expect(req.Method).To(Equal(http.MethodGet))
				Expect(req.URL.String()).To(Equal("https://api.example.com/rovers/test-group--test-team--test-rover/secret/status"))

				responseBody := `{"clientId":"new-client-id","processingState":"done","overallStatus":"complete","clientSecret":"new-secret-value"}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(responseBody)),
					Header:     make(http.Header),
				}, nil
			}).Times(2)

			// Create the rover handler
			handler := v0.NewRoverHandlerInstance()
			handler.Setup(testCtx)

			// Call ResetSecret
			status, err := handler.ResetSecret(testCtx, "test-rover")

			// Verify the results
			Expect(err).NotTo(HaveOccurred())
			Expect(status.ClientId).To(Equal("new-client-id"))
			Expect(status.ClientSecret).To(Equal("new-secret-value"))
			Expect(status.OverallStatus).To(Equal("complete"))

			// Verify mock expectations
			mockClient.AssertExpectations(GinkgoT())
		})

		It("should handle errors from the API", func() {
			// Configure mock to return error response
			mockClient.EXPECT().Do(mock.AnythingOfType("*http.Request")).RunAndReturn(func(req *http.Request) (*http.Response, error) {
				// Return an error response
				responseBody := `{"type":"ValidationError","status":400,"title":"Reset Failed","detail":"Invalid rover name","instance":"PATCH/rovers/secret"}`
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Body:       io.NopCloser(strings.NewReader(responseBody)),
					Header:     make(http.Header),
				}, nil
			})

			// Create the rover handler
			handler := v0.NewRoverHandlerInstance()
			handler.Setup(testCtx)

			// Call ResetSecret
			_, err := handler.ResetSecret(testCtx, "invalid-rover")

			// Verify error
			Expect(err).To(HaveOccurred())
			apiErr, ok := common.AsApiError(err)
			Expect(ok).To(BeTrue())
			Expect(apiErr.Title).To(Equal("Reset Failed"))
			Expect(apiErr.Detail).To(Equal("Invalid rover name"))

			// Verify mock expectations
			mockClient.AssertExpectations(GinkgoT())
		})
	})
})
