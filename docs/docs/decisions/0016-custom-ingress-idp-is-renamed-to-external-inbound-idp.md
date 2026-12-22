---
title: "Custom Ingress IdP is renamed to External Inbound IdP"
status: accepted
date: 2026-12-08
origin: authored
domains: [admin, api, gateway, identity, rover]
---

## Context

The initial concept calls it *Custom Ingress IdP*. We noticed that agent output
and also our own discussions tended to move away from this wording in favor of
*External Inbound IdP*.

Some thoughts:

- *Custom* conveys that the implementation of each IdP is custom. However the
  platform's own IdP is also technically *custom*. *External* would convey
  that the IdP is external to the platform and is not configured by us.
- *Ingress* has the problem that it is associated with the Kubernetes concept
  of an Ingress, which has nothing to do with this. *Inbound* does not have this
  existing association, it only describes which direction we are talking about
  in gateway terms. Another option would be *downstream*/*upstream*, but this
  will likely get confusing
- We are already using the term *external* for outbound IdPs. This would be a
  natural extension

## Decision

Chosen option: "External Inbound IdP".

## Options considered

- **External Inbound IdP** (chosen)
- **Custom Ingress IdP**
- Any mixture of the terms

## Consequences

- Concepts, ADRs, stories, documentation and UIs use the term
  *External Inbound IdP*.
- Resource names and identifiers use the same term, e.g. the zone feature
  `ExternalInboundIdp`.
