---
title: "External client identities are exclusive per environment"
status: accepted
date: 2026-12-11
origin: authored
domains: [api, application, gateway]
---

## Context

A subscriber to an exposure with an external inbound IdP declares its client ID
at that IdP. The client ID becomes a gateway consumer and an entry on the
route's access list.

Can several applications subscribe with the same client ID at the same
IdP?

Previous proposals:

- Earlier proposals say the client ID is "mandatory, unique per issuer".
  A client ID is always unique within its IdP, so it is not clear if this means
  "only one application may use it".
- An earlier proposal assumed one Consumer for "the same client but different
  IDPs".

## Decision

Chosen option: "Exclusive, but implemented so we can move to 'shared' later".

## Options considered

- **Exclusive, but implemented so we can move to 'shared' later** (chosen)
- **Shared**
- **Exclusive**
- **Configurable per IdP**

### Shared

- Several applications can subscribe with the same client ID at the same IdP.
- Matches setups where one client is used by several teams or applications.
- The gateway cannot tell which application made a call. Logs and metrics show
  only the client ID.

### Exclusive

- A client ID at one IdP belongs to exactly one application. A second
  application with the same client ID is blocked.
- Clear ownership in logs, metrics and UIs.
- The first application claims the client ID. A team can claim a client ID that
  belongs to another team, and the platform cannot check it.

### Configurable per IdP

- Default is "exclusive", but we have the option to set the IdP to a "shared"
  mode.
- A mode change would not trigger re-approvals.

### Exclusive, but implemented so we can move to 'shared' later

- A client ID at one IdP belongs to one application, enforced by a
  uniqueness check in the control plane.
- The gateway consumer and `Consumer` CR lifecycle stay compatible with sharing,
  so relaxing the check later requires no migration of Kong consumers or
  `Consumer` CRs.

## Consequences

- **Exclusivity check:** The control plane enforces per environment (consistent
  with ADR 0017) that at most one application uses a given
  `(IdP, clientId)` pair.
- **One Kong consumer per `(IdP, clientId)`:** With ADR 0024, a single route
  trusts multiple external IdPs and the platform IdP, which can use different
  `clientIdClaim` values (`azp` vs. `client_id`). Consumer-scoped plugins
  (`acl`, `jumper_config`, rate limiting, IP restriction) require a distinct
  Kong consumer per `(IdP, clientId)`. The `jwt-keycloak` plugin therefore
  needs per-issuer configuration for both `clientIdClaim` and a consumer prefix
  (e.g. `ext--<idp>--<clientId>`), avoiding collisions across IdPs and with
  the platform IdP (`<team>--<app>`).
- **Jumper consumer lookup and security logging:** `JumperConfig` currently
  resolves the consumer from `jwt.claims["clientId"]` (a platform IdP claim),
  and `securitylog.lua` also hardcodes `jwt.claims["clientId"]`. External tokens
  use `azp` or `client_id` without the consumer prefix, so Jumper must be
  updated to resolve the consumer from the matched Kong consumer's `custom_id`
  (so per-consumer `jumper_config` entries match), and security logging must
  handle external tokens.
- **Consumer CR ownership:** External `Consumer` CRs live in the zone namespace
  without an `Application` owner reference. This keeps the lifecycle compatible
  with a future switch to "shared" without migrating existing `Consumer` CRs.
