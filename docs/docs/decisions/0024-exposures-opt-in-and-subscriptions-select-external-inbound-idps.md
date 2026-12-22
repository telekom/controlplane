---
title: "Exposures opt in and subscriptions select external inbound IdPs"
status: accepted
date: 2026-12-08
origin: authored
domains: [admin, api, approval, gateway, rover]
---

## Context

Until now, all concepts and ADRs assumed that the provider names the allowed
IdPs on the exposure, and that the subscriber only adds its client ID.

In previous discussions, this model caused many questions for cross-zone
subscriptions:

- The token arrives at the gateway of the subscriber zone. That gateway
  validates it. In the target architecture, the exposure zone receives
  only a mesh token and does not need to trust the external issuer.
- Each zone has its own allowlist of IdPs. An IdP that the exposure names may
  not be allowed in the subscriber zone.
- Which zone's allowlist applies, and where is the IdP checked?

IdPs are stored per environment (ADR 0017), so one IdP name always refers to the
same issuers in every zone.

A different model came up: the exposure only opts in, and the subscription names
the IdP. The provider checks the IdP of each subscriber in the approval.

The following examples show the target state, including cross-zone support.

<!-- code-block: Shows exposure opt-in in zone-a. -->
```yaml
# Exposure in zone-a (config format per ADR 0020)
spec:
  zone: zone-a
  exposures:
    - basePath: /foobar/v1
      visibility: World
      security:
        externalInboundIdentityProviders:
          # optional; defaults to the exposure zone setting
          allowed: true
```

<!-- code-block: Shows a subscription in the exposure zone. -->
```yaml
# Subscription in zone-a (config format per ADR 0020)
spec:
  zone: zone-a
  subscriptions:
    - basePath: /foobar/v1
      security:
        externalInboundIdentityProviders:
          - name: entra-id
            clientId: application-a
```

<!-- code-block: Shows a cross-zone subscription. -->
```yaml
# Subscription in zone-b (config format per ADR 0020)
spec:
  zone: zone-b
  subscriptions:
    - basePath: /foobar/v1
      security:
        externalInboundIdentityProviders:
          - name: entra-id
            clientId: application-b
```

In this model:

- The allowlist of the subscriber zone decides if the subscriber can use the
  IdP.
- The opt-in of the exposure zone, or of the exposure itself, decides if the
  exposure accepts subscriptions with an external inbound IdP.
- The gateway of the subscriber zone validates the external token and mints the
  token for the next hop. For a cross-zone subscription, the exposure zone
  receives a mesh token. It does not need to trust the external issuer.
- The approval is the only place where the provider accepts or rejects a
  specific IdP.

### What the provider approves

The approval covers the subscriber and its external identity:

| Value | Source | Change triggers re-approval |
|---|---|---|
| Team and application of the subscriber | Subscription, as today | No. Another application is a new subscription. |
| IdP name | Subscription | Yes, when adding an entry or changing its name. Removing an entry does not trigger re-approval (not a trust extension). |
| Issuer URLs and client ID claim (e.g. `azp`) | The `ExternalIdentityProvider` with this name (ADR 0018) | Not possible. The fields are immutable. |
| Client ID | Subscription | Yes |

The issuer URLs and client ID claim of an `ExternalIdentityProvider` are
immutable (enforced by the k8s CRD). If an IdP needs to change its issuer URL,
platform admins have to create a new IdP and add it to the zone allowlists.
Consumers then have to add the new version to their subscriptions, e.g.:

<!-- code-block: Shows both IdPs during migration. -->
```yaml
spec:
  zone: zone-a
  subscriptions:
    - basePath: /foobar/v1
      security:
        externalInboundIdentityProviders:
          - name: entra-id
            clientId: application-a
          - name: entra-id-v2 # the new IdP with the new URL
            clientId: application-a
```

The new subscription has to be approved by the provider. The old configuration
keeps working at runtime. Removing `entra-id` once the migration completes does
not require re-approval, because it narrows rather than extends trust.

The approval references the IdP by name. How to handle deletion and
recreation of an IdP under the same name requires a separate decision.

The provider cannot check who owns the client at the external IdP. The approval
only confirms that the provider accepts this client of this IdP.

## Decision

Chosen option: "Opt-in on zone level + exposure level override".

## Options considered

- **Opt-in on zone level + exposure level override** (chosen)
- **The exposure names the IdP(s)**
- **The exposure opts in, the subscription names the IdP**
- **No opt-in on the exposure**
- **Opt-in on zone level only**

### The exposure names the IdP(s)

<!-- code-block: Shows the alternative exposure configuration. -->
```yaml
exposures:
  - basePath: /foobar/v1
    externalInboundIdps:
      - name: entra-id
```

- The model of the earlier concepts
- The provider decides once, for all subscribers.
- Cross-zone needs a rule for the case that the IdP is allowed in the exposure
  zone, but not in the subscriber zone.

### The exposure opts in, the subscription names the IdP

- The model shown above.
- The provider decides per subscription in the approval.
- Only the allowlist of the subscriber zone applies. This is the zone whose
  gateway validates the token.
- With auto approval or trusted teams, every IdP of every subscriber zone is
  accepted without review. In this case, the trust lies entirely with the zone
  admin to allowlist the correct IdPs.

### No opt-in on the exposure

- Every exposure accepts subscriptions with an external inbound IdP. The
  approval is the only check.
- Providers that don't know about this new feature might become confused when
  making approval decisions

### Opt-in on zone level only

- The zone admin can opt into the feature for all exposures on that zone (the
  exposure zone).
- Existing exposures with auto approval or trusted teams accept every
  allowlisted IdP of every subscriber zone, without any action of the provider.

### Opt-in on zone level + exposure level override

- The zone admin can opt into the feature for all exposures on that zone (the
  exposure zone).
- Providers can still set
  `security.externalInboundIdentityProviders.allowed: true | false` to override
  the zone-wide decision.
- If the zone opts in, existing exposures with auto approval or trusted teams
  accept every allowlisted IdP of every subscriber zone, unless the provider
  sets `false`. See ADR 0021.

## Consequences

- On `Zone`, `spec.externalIdentityProviders.inbound.allowedByDefault` controls
  whether exposures in that zone accept external inbound IdP subscriptions by
  default (see ADR 0018). Its default value is `false`.
- If an exposure omits `security.externalInboundIdentityProviders.allowed`, it
  inherits `allowedByDefault` from its exposure zone.
- Setting `allowed: true` or `allowed: false` on the exposure overrides the zone
  setting.
- Each zone has two independent roles: the **exposure zone** provides the
  default opt-in (`allowedByDefault`), while the **subscriber zone** provides
  the gateway allowlist (`allowed`) and validates the external token.
- Adding `security.externalInboundIdentityProviders` to a subscription does not
  disable the platform IdP for that subscription: the subscriber can still
  authenticate with its platform IdP client as well.
