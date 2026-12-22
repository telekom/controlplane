---
title: "External inbound IdPs use existing approval strategies"
status: accepted
date: 2026-12-11
origin: authored
domains: [api, approval, rover]
---

## Context

Today an exposure sets one of the approval strategies `Auto`, `Simple` or
`FourEyes`. Since the new controlplane it can also list trusted teams, whose
subscriptions are approved immediately.

With an external inbound IdP, the subscriber declares a client ID that the
platform does not manage. The platform cannot check that the client belongs to
the subscribing team. In the previous concepts, we declared that it should be
the provider's responsibility to check that the client is configured correctly.

With ADR 0024, the exposure no longer names the IdPs. The subscription names the
IdP, and the approval is the only place where the provider accepts a specific
IdP and client. The zone can opt in for all its exposures. So existing exposures
with `Auto` or trusted teams can accept subscriptions with any allowlisted IdP,
without any action of the provider.

Some thoughts:

- The provider can't really check correctness of clients anyways, and providers
  are unlikely to talk to the IdP team to confirm the client is right
- It's the consumer's responsibility to set the correct client, although
  disallowing auto-approval can prevent mistakes
- Auto approval is intended for APIs that everyone should be able to access.
  This should also work for organizations using external IdPs.

## Decision

Chosen option: "Allow auto approval as today".

## Options considered

- **Allow auto approval as today** (chosen)
- **No auto approval**
- **Allow auto approval only if the provider opts in explicitly**
- **Allow auto approval only where the IdP allows it**

### No auto approval

- For a subscription with an external inbound IdP, `Auto` and trusted teams do
  not apply. The approval request is handled as `Simple`, or as `FourEyes` if
  the exposure sets it.
- Subscriptions with the platform IdP keep the strategy of the exposure.
- More work for providers with many subscribers.

### Allow auto approval as today

- All strategies and trusted teams work as for platform IdP subscriptions.
- The provider accepts that any client of any allowlisted IdP can be added by
  any team.
- The provider loses the ownership check of the client ID.

### Allow auto approval only if the provider opts in explicitly

- Auto approval applies only if the exposure sets
  `security.externalInboundIdentityProviders.allowed: true` itself.
- If the exposure only inherits the opt-in of the zone, the approval request is
  handled as `Simple`.
- Existing exposures with `Auto` do not accept external clients without review
  after a zone opts in.

### Allow auto approval only where the IdP allows it

- The `ExternalIdentityProvider` (ADR 0018) decides if auto approval is possible
  for subscriptions that use it, for example with a field `autoApprovalAllowed`.
- Platform operators can allow it for IdPs they trust, such as internal Keycloak
  realms, and forbid it for others.
- Adds a configuration option that needs admission checks and documentation.

## Consequences

- Subscriptions with external inbound IdPs use the exposure's approval strategy
  and trusted teams, just like platform IdP subscriptions.
- **Planned follow-up (approval policies):** We may introduce *approval
  policies* in the control plane later. Approval policies would let us declare
  what triggers re-approvals and which approvals are required from whom.
  Implementers should keep this in mind so the approval logic stays easy to
  extend, or consider introducing a simple version directly if the effort is
  small.
