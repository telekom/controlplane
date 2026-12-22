---
title: "External inbound IdPs are stored at environment level"
status: accepted
date: 2026-12-08
origin: authored
domains: [admin, api, approval, gateway, identity]
---

## Context

We need to keep track of a few data points regarding each external inbound
identity provider:

- **name**: The internal alias/id we give this IdP
- **displayName**: Equivalent human-readable name to be displayed in UIs
- **clientIdClaim**: Which claim is used as client_id for that particular IdP
  (e.g. *azp* or *client_id*)
- **issuers**: The issuer URLs used to validate tokens from the IdP (see ADR
  0018)

These then need to be referenced by multiple controlplane domains, including
api, approval, admin and gateway.

## Decision

Chosen option: "Store at environment level".

## Options considered

- **Store at environment level** (chosen)
- **Store at zone level**
- **Store at realm level**

### Store at zone level

The external inbound IdPs are stored at zone level. This has the following
consequences:

- Zone admins can administer IdPs independently from each other
- An IdP called *keycloak* could have different issuers in different zones
- Meshing will become confusing for users: When the same IdP alias refers to
  different underlying IdPs on different zones, it can become unclear to the
  user which IdP they are actually approving, if they make cross-zone approval
  decisions
- Documentation of available IdPs will be done on the zone specific pages

### Store at environment level

The external inbound IdPs are stored at environment level (e.g. *development*
or *production*). This has the following consequences:

- Global administration of IdPs
- Per-zone allowlist will still be possible, but now references the global
  configuration and needs to be maintained separately
- No confusion for users when approving cross zone subscriptions: One alias
  refers to the same set of issuers in every zone
- Documentation has to be done globally for each environment with zone specific
  documentation only showing which IdP is allowlisted

### Store at realm level

Similar to *environment*, but different configs per realm possible. This means
finer granularity but more config overhead.
