---
title: "External inbound IdPs extend the existing security block"
status: accepted
date: 2026-12-11
origin: authored
domains: [api, rover, rover-server, rover-ctl]
---

## Context

Providers need to be able to configure their exposures with external inbound
IdPs. We need to decide on a config format.

### Original proposed format

The original feature concept proposed a new top level object on the exposure:
`spec.exposures[].authentication`. This would mean the following separation:

- `spec.exposures[].authentication`: The inbound security config lives here
- `spec.exposures[].security`: The outbound security config lives here

Problems with this approach:

- The term *security* implies that all auth-related settings are underneath it.
  It will be unclear to the user what the difference between security and
  authentication is. We will have to explain this well in documentation.
- We add a new top-level field to the exposure, which already has many and might
  become bloated
- Some features (like claims or scopes) will exist in both inbound and outbound
  directions. It will be confusing for customers, which is which.

### Current state of the config

In `rover.yaml`, `security` is a `oneOf` discriminated on `type` (`oauth2` or
`basicAuth`), with all fields flat directly under `security`:

- `type: oauth2`:
  - `claims.aud`: Provider-facing `aud` claim configuration
  - `scopes`: Scopes that are always added to the upstream call
  - `tokenEndpoint`, `clientId`, `clientSecret`, `tokenRequest`, `username`,
    `password`, `grantType`: Outbound external IdP configuration
- `type: basicAuth`:
  - `username`, `password`: Provider-facing basic-auth configuration (only for
    internet-facing zones)

See
[security reference](../user-journey/features/security.mdx)
for more details.

### Fields with different meaning on subscription and exposure

Some fields have different meaning on each side. An example is `scopes`:

- On the exposure it declares scopes that should always be applied to upstream
  requests
- On the subscription it declares scopes that should only be applied for this
  specific consumer

## Decision

Chosen option: "Add `security.externalInboundIdentityProviders` without breaking
changes".

We reuse the existing `security` block without breaking changes for now, because
the future of this feature is still unclear, especially with incoming H2M
changes. Both exposures and subscriptions use
`security.externalInboundIdentityProviders` (see ADR 0024 for the exposure
opt-in and subscription selection):

<!-- code-block: Shows the chosen Rover configuration format. -->
```yaml
# subscription (inbound only, no outbound config)
security:
  externalInboundIdentityProviders:
    - name: partner-a
      # value of the IdP's clientIdClaim (azp or client_id)
      clientId: billing

# subscription (combined with outbound oauth2 config)
security:
  externalInboundIdentityProviders:
    - name: partner-a
      clientId: billing
  # outbound config (flat under security, unchanged)
  type: oauth2
  clientId: xyz
  clientSecret: secret

# exposure
security:
  externalInboundIdentityProviders:
    allowed: true # or false
```

## Options considered

- **Add `security.externalInboundIdentityProviders` without breaking changes**
  (chosen)
- **Keep the originally proposed format**
- **Move the new configuration under
  `spec.exposures[].security.inboundIdentityProviders`**
- **Introduce a breaking change to align formats**

### Keep the originally proposed format

<!-- code-block: Shows the original authentication block proposal. -->
```yaml
spec:
  zone: zone-a
  exposures:
    - type: api
      basePath: /eni/echo/v1
      upstream: https://echo-backend.internal.example/v1
      visibility: Zone
      approval: Simple
      authentication:
        identityProvider:
          issuer: https://keycloak.internal.example/realms/partner-a
      security:
        type: oauth2
        tokenEndpoint: https://backend-idp.example/token
        grantType: CLIENT_CREDENTIALS
        clientId: billing-gateway
```

### Move the new configuration under `spec.exposures[].security.inboundIdentityProviders`

This would reuse the existing `security` model and add an additional field for
inbound IdP configuration.

<!-- code-block: Shows the alternative inbound identity provider field. -->
```yaml
# /billing exposure
security:
  inboundIdentityProviders:
    - name: partner-a
  type: oauth2
  tokenEndpoint: https://backend-idp.example/token
  grantType: CLIENT_CREDENTIALS
  clientId: billing-gateway
  scopes: ...

# /billing subscription
security:
  identityProviders:
    - name: partner-a
      clientId: xyz
```

This would introduce a kind of weird asymmetrical shape, because outbound config
lives on a different level than inbound.

### Introduce a breaking change to align formats

We move the existing fields into `spec.exposures[].security.outbound`.
This is a breaking change but introduces the clearest naming.

<!-- code-block: Shows separate inbound and outbound configuration. -->
```yaml
# /billing exposure
security:
  identityProviders:
    inbound:
      - name: partner-a
    outbound:
      type: oauth2
      tokenEndpoint: https://backend-idp.example/token
      grantType: CLIENT_CREDENTIALS
      clientId: billing-gateway
  scopes:
    - foo

# /billing subscription
security:
  identityProviders:
    inbound:
      - name: partner-a
    outbound:
      oauth2:
        clientId: billing
  scopes:
    - foo
```

We could initially map one to the other, deprecate the old fields, and slowly
migrate customers away. This is the most "future proof" solution, as both sides
of the security config can be extended independently from each other

Here we would have the option to move features that don't really have anything
to do with the identity provider outside of `security.identityProviders` in the
future, such as `scope` configuration. Although this would need further
discussion.

## Consequences

- In the `rover-server` OpenAPI schema (`Security`), `type` is currently
  required to discriminate between `oauth2` and `basicAuth`. The schema must be
  extended so `externalInboundIdentityProviders` is allowed both standalone
  (without `type`) and alongside `type: oauth2` or `type: basicAuth`.
- In the future we want to align the internal config structure of the new
  controlplane with the external schema, so we don't have to do any mapping in
  the target state.
