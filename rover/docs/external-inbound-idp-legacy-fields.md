<!--
SPDX-FileCopyrightText: 2026 Deutsche Telekom AG

SPDX-License-Identifier: CC0-1.0
-->

# External inbound IdP: inventory of legacy security fields

This inventory records how today's exposure and subscription security settings flow through both Rover mappers.
`security.externalInboundIdentityProviders` is added flat alongside these settings without breaking changes, while `security.type` becomes optional when only `externalInboundIdentityProviders` is set.
It separates outbound IdP credentials from provider token claims and from Basic Auth, because they configure different things.

Abbreviations used in the tables:

- API: rover-server public API, `rover-server/api/openapi.yaml`. Paths are relative to `security` with `type: oauth2` (schema `Oauth2`) or `type: basicAuth` (schema `BasicAuth`).
- In and Out: `rover-server/internal/mapper/rover/in/` (API to CRD) and `.../out/` (CRD to API read-back).
- CRD: `rover/api/v1/security_types.go`, under `spec.exposures[].api.security.m2m` or `spec.subscriptions[].api.security.m2m`.
- Domain: `api/api/v1/security_types.go` on `ApiExposure.spec.security.m2m` or `ApiSubscription.spec.security.m2m`, set by `rover/internal/handler/rover/api/exposure.go` (`mapSecurityToApiSecurity`) and `subscription.go` (`mapSubscriberSecurityToApiSecurity`).
- Handler test: `rover/internal/handler/rover/api/security_mapping_test.go`.
- In and Out also have `security_characterization_test.go`, which pins further combinations of the fields below, including AI exposures and subscriptions.

## Outbound IdP settings

These settings configure how the gateway fetches an upstream token from the provider's external IdP.

| API path | CRD path | Domain path | What it configures | Test coverage |
|---|---|---|---|---|
| Exposure `tokenEndpoint` | `m2m.externalIDP.tokenEndpoint` | `m2m.externalIDP.tokenEndpoint` | Token endpoint of the provider's external IdP. A non-empty value creates `externalIDP` in In. | In/Out `exposure_security_test.go`, handler test |
| Exposure `tokenRequest` (`body`, `header`) | `m2m.externalIDP.tokenRequest` (`client_secret_post`, `client_secret_basic`) | same | Client authentication method at the token endpoint | In/Out `exposure_security_test.go`, handler test |
| Exposure `grantType` | `m2m.externalIDP.grantType` | same | Grant type of the token request | In/Out `exposure_security_test.go`, `rover/api/v1/rover_types_test.go` (CEL), handler test |
| Exposure `clientId`, `clientSecret`, `clientKey`, `refreshToken` | `m2m.externalIDP.client.*` | same | Provider client credentials at the external IdP. Set only when `clientId` is non-empty. | In/Out `exposure_security_test.go`, `rover_types_test.go` (secret/key CEL), handler test |
| Exposure `username`, `password` | `m2m.externalIDP.basic.*` | same | Provider resource-owner credentials for the password grant. Set only when `username` is non-empty. | In/Out `exposure_security_test.go`, `rover_types_test.go` (password CEL), handler test |
| Subscription `clientId`, `clientSecret`, `clientKey`, `refreshToken` | `m2m.client.*` | same | Subscriber client credentials sent to the provider's external IdP | In/Out `subscription_security_test.go`, `rover-server/.../in/subscription_test.go`, handler test |
| Subscription `username`, `password` with OAuth2 fields | `m2m.basic.*` | same | Subscriber resource-owner credentials for the password grant | In/Out `subscription_security_test.go`, handler test (Basic Auth case only) |
| Subscription `grantType` | `m2m.grantType` | same | Overrides the exposure grant type for this subscriber | In/Out `subscription_security_test.go`, handler test |
| Subscription `tokenRequest` | `m2m.tokenRequest` | same | Overrides the exposure token request method. An empty value keeps the exposure method. | In/Out `subscription_security_test.go`, handler test |
| Subscription `scopes` | `m2m.scopes` | same | Scopes requested by the subscriber's token request | In/Out `subscription_security_test.go`, handler test |

The API domain consumes `externalIDP` through `ApiExposure.HasExternalIdp()` in `api/api/v1/apiexposure_types.go` (true when `tokenEndpoint` is non-empty).
`api/internal/handler/util/route_util.go` (`mapSecurity`, `mapExternalIDP`) copies it to the gateway route.
Subscriber settings are consumed in `api/internal/handler/apisubscription/handler.go` and the remote subscription handlers.

## Provider token claims and platform-token settings

These fields configure the platform-issued gateway token (the LMS token) that the provider validates.
They are not outbound IdP credentials and stay separate from external IdP settings.

| API path | CRD path | Domain path | What it configures | Test coverage |
|---|---|---|---|---|
| Exposure `scopes` (no `tokenEndpoint`) | `m2m.scopes` | `m2m.scopes` | Scopes the platform token must carry for this exposure | In/Out `exposure_security_test.go`, `in/exposure_test.go`, handler test |
| Exposure `claims.aud.value` | `m2m.claims.aud.value` | `m2m.claims.aud.value` | Literal `aud` claim in the gateway token | In/Out `exposure_security_test.go`, handler test |
| Exposure `claims.aud.valueFrom` (`PROVIDER_CLIENT_ID`, `CONSUMER_CLIENT_ID`, `BASE_PATH`) | `m2m.claims.aud.valueFrom` | `m2m.claims.aud.valueFrom` (kept symbolic) | Derived `aud` claim. `ResolveExposureClaims` in `route_util.go` resolves static sources. Jumper resolves `CONSUMER_CLIENT_ID`. | In/Out `exposure_security_test.go`, `in/exposure_test.go`, handler test |

Exposure `scopes` share one field with outbound use: when `tokenEndpoint` is also set, Out returns them next to the external IdP settings (`out/exposure.go`, test "must map combined scopes with ExternalIDP").

## Basic Auth

| API path | CRD path | Domain path | What it configures | Test coverage |
|---|---|---|---|---|
| Exposure `type: basicAuth`, `username`, `password` | `m2m.basic.*` | `m2m.basic.*` | Basic Auth credentials the gateway sends to the provider backend | In/Out `exposure_security_test.go`, `rover_types_test.go` (CEL), handler test |
| Subscription `type: basicAuth`, `username`, `password` | `m2m.basic.*` | `m2m.basic.*` | Subscriber-specific Basic Auth credentials for the backend | In/Out `subscription_security_test.go`, handler test |

## Observations

- Subscriber `m2m.basic` has two meanings. Out (`usesBackendBasicAuth` in `out/subscription.go`) returns `basicAuth` only when `client`, `scopes`, and `grantType` are empty. Otherwise it returns password-grant credentials under `oauth2`. The CRD and domain store both in the same field.
- Exposure Basic Auth (`m2m.basic`) and exposure password-grant credentials (`m2m.externalIDP.basic`) use different CRD paths, but subscriber Basic Auth and subscriber password-grant credentials do not.
- In applies defaults for exposures only: an empty `grantType` becomes `client_credentials` and an empty `tokenRequest` becomes `client_secret_basic` (`in/exposure.go`). Subscriber values have no default (`subscriberTokenRequestAPIToCRD`).
- In accepts `tokenRequest: basic` as an alias for `client_secret_basic`, but the OpenAPI enum lists only `body` and `header`. Out maps unknown CRD values through unchanged.
- In drops subscriber security that sets only `grantType` or `tokenRequest`, because it creates `m2m` only when `basic`, `client`, or `scopes` is set. This matches the subscriber CEL rule.
- OpenAPI says subscriber `claims` are "ignored", but `validateSubscription` in `in/subscription.go` rejects them with a validation error.
- AI exposure mapping (`mapAiExposureSecurity` in In, `mapAiExposure` in Out) drops `claims` and `refreshToken`. API exposure mapping keeps both.
- Out drops `claims` when `externalIDP` is set. The CEL rule forbids that combination, so no data is lost for valid objects.
- CEL rules in `security_types.go` (duplicated in the API domain): `externalIDP` excludes `basic`; `scopes` exclude `basic`; `claims` exclude `externalIDP` and `basic`; `externalIDP.basic` requires `grantType: password`; `clientSecret` excludes `clientKey`, and one of them is required; exposure `m2m` needs one of `externalIDP`, `basic`, `scopes`, `claims`; subscriber `m2m` needs one of `client`, `basic`, `scopes`.
- Coverage gaps: no CEL test for the `claims` exclusion rules or for `scopes` with `basic`; no test for the AI exposure drop of `claims` and `refreshToken`.
