---
title: "External inbound IdPs use a dedicated resource"
status: accepted
date: 2026-12-08
origin: authored
domains: [admin, api, gateway, identity]
---

## Context

We need to keep track of a few data points regarding each external inbound
identity provider:

- **name**: The internal alias/id we give this IdP
- **displayName**: Equivalent human-readable name to be displayed in UIs
- **clientIdClaim**: Which claim is used as client_id for that particular IdP
  (e.g. *azp* or *client_id*)
- **issuers**: The issuer URLs used to validate tokens from the IdP

These need to be stored, to be referenced by other resources and controllers.

## Decision

- Chosen option: "New `ExternalIdentityProvider` CRD".
- Chosen option (direction): "Mark the direction".
- Chosen option (issuers per IdP): "List of issuers". On
  `ExternalIdentityProvider`, `issuers`, `clientIdClaim` and `type` are
  immutable.

## Options considered

- **New `ExternalIdentityProvider` CRD** (chosen)
- **List in environment/zone resource**

### List in environment/zone resource

We extend the **Zone** or **Environment** resource with a new list. Example:

<!-- code-block: Illustrates the alternative inline IdP configuration. -->
```yaml
apiVersion: admin.cp.ei.telekom.de/v1
kind: Zone
metadata:
  name: zone-a
spec:
  features:
    - name: ExternalInboundIdp
      enabled: true
  externalIdentityProviders:
    inbound:
      - name: partner-a # referenced by exposures; appears in logs
        displayName: Partner A
        issuer: https://idp-a.example/realms/partner
        clientIdClaim: azp # azp | client_id
      - name: partner-b
        displayName: Partner B
        issuer: https://idp-b.example/realms/partner
        clientIdClaim: azp
```

### New `ExternalIdentityProvider` CRD

We introduce a new CRD `ExternalIdentityProvider` next to the existing
`IdentityProvider` (used to manage platform IdPs) in the identity domain.
Example:

<!-- code-block: Shows the chosen resource and zone configuration. -->
```yaml
apiVersion: identity.cp.ei.telekom.de/v1
kind: ExternalIdentityProvider
metadata:
  name: my-great-idp # name instead of alias
  namespace: development
  labels:
    cp.ei.telekom.de/environment: development
spec:
  displayName: My Great IdP
  type: inbound # as opposed to outbound (could be implemented later)
  issuers:
    - https://idp.example.org/realms/partner
  clientIdClaim: azp # azp | client_id
---
apiVersion: admin.cp.ei.telekom.de/v1
kind: Zone
metadata:
  name: zone-a
  namespace: development
  labels:
    cp.ei.telekom.de/environment: development
spec:
  features:
    - name: ExternalInboundIdp
      enabled: true
  externalIdentityProviders:
    inbound:
      # Default for exposures in this zone (default: false; see ADR 0024)
      allowedByDefault: false
      # Allowlist of ExternalIdentityProvider names trusted by this gateway
      allowed:
        - name: my-great-idp
```

The `ExternalIdentityProvider` lives in the environment namespace (ADR 0017).

### Additional Question: Do we need an explicit `inbound` direction?

Both examples above mark the direction in some way:
`externalIdentityProviders.inbound` on the zone, or `spec.type: inbound` on the
CRD and `externalIdentityProviders.inbound` on the zone.

The existing external IdP feature (outbound, configured by the provider in
`security`) does not use a stored IdP resource today.

#### Options

- **Mark the direction:** Keep `type: inbound` and the `inbound` level. Outbound
  IdPs can be added later without a schema change.
- **No direction:** Drop both. Every stored IdP is an inbound IdP. If outbound
  IdPs are stored later, a new field or resource is needed.

### Additional Question: Can one IdP have more than one issuer URL?

One IdP can issue tokens with different `iss` values for the same set of
clients. Examples:

- **Several DNS names:** Keycloak uses the hostname of the token request in
  `iss`, unless a fixed hostname is configured. A realm that is reachable
  through an internal and an internet hostname issues two `iss` values.
- **Failover:** the IdP runs a secondary instance with its own hostname. Tokens
  from both instances must be accepted.

All issuers of one IdP must share the same clients. A client ID must identify
the same client at every issuer of the IdP, because the approval only covers the
IdP name and the client ID (ADR 0024).

<!-- code-block: Shows multiple issuer URLs for the same client set. -->
```yaml
kind: ExternalIdentityProvider
metadata:
  name: partner-a
spec:
  type: inbound
  issuers:
    # internal hostname
    - https://idp-a.internal.example/realms/partner
    # internet hostname of the same realm
    - https://idp-a.example/realms/partner
  clientIdClaim: azp
```

Multiple issuers in a single IdP must not be used for:

- **Several realms:** each realm has its own clients. `xyz` in realm A and `xyz`
  in realm B can be different clients. Each realm is a separate IdP.
- **Migrations:** a new issuer is a new IdP. The subscription lists the old and
  the new IdP during the migration (ADR 0024).

#### Options

- **Exactly one issuer:** Simplest to implement. DNS names and failover
  instances need one IdP each, and the subscription must list all of them.
- **List of issuers:** One IdP covers all hostnames and instances. We could add
  a limit to the list length.
- **One issuer plus an explicit fallback issuer:** a field like `fallbackIssuer`
  has the same effect as a list with 2 entries, but limits it to exactly one
  additional issuer.
