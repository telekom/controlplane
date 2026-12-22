---
title: "Zone setting changes preserve working routes unless trust is withdrawn"
status: accepted
date: 2026-12-11
origin: authored
domains: [admin, api, identity, rover]
---

## Context

Four admin or operator changes can put an already applied Rover into conflict
with its zone or environment without anyone changing the Rover:

- **Feature disabled:** a zone disables the `ExternalInboundIdp` feature.
- **Zone default changed:** an exposure zone changes
  `spec.externalIdentityProviders.inbound.allowedByDefault` (ADR 0018, ADR
  0024).
- **IdP removed from allowlist:** a subscriber zone removes an IdP from
  `spec.externalIdentityProviders.inbound.allowed` (ADR 0018, ADR 0024).
- **IdP deleted:** an operator deletes an `ExternalIdentityProvider` from the
  environment (ADR 0017, ADR 0018; its `issuers`, `clientIdClaim` and `type`
  fields are immutable).

Two existing decisions constrain how the control plane handles these conflicts:

- **ADR 0019 (apply time):** an invalid Rover change must not break a runtime
  that worked before.
- **[ADR 0007](./0007-validation-runs-in-the-schema-first-then-the-webhook.md)
  (accepted):** admission webhooks reject only checks
  whose result cannot change later. Checks that depend on another mutable
  resource (zone settings or subscriptions) belong in controllers: the apply
  succeeds, the controller marks the affected resource `Blocked` with the
  reason, and the resource heals once the conflict clears. Note that the
  controlplane codebase does not consistently apply ADR 0007 today: most
  existing webhooks still check mutable zone or cross-resource state (such as
  zone existence, zone features, presets, or trusted teams) on the whole object
  without update ratcheting.

Rover field names below use the accepted ADR 0020 format
(`security.externalInboundIdentityProviders`).

## Decision

| Scope                                                               | Chosen option                                            | Runtime effect                                                                                 |
| ------------------------------------------------------------------- | -------------------------------------------------------- | ---------------------------------------------------------------------------------------------- |
| Question 1 (Rover apply vs. zone)                                   | **C.** Accept apply, block conflicting resources         | Existing routes keep working                                                                   |
| Question 2 (Exposure cannot accept, Cases 1 & 2)                    | **D.** Block the exposure                                | Existing routes keep working; updates and subscriptions pause until fixed                      |
| Question 3, Change 1 (`allowedByDefault: false`)                    | **A.** Block subscriptions, keep access                  | External access keeps working                                                                  |
| Question 3, Change 2 & 3 (feature disabled, IdP removed or deleted) | **D.** Reject while in use, with force override possible | Rejected by default; with override, external access removed immediately and the platform IdP keeps working |

Rationale:

- Rover changes and turning off `allowedByDefault` never break working traffic.
- Disabling `ExternalInboundIdp`, removing an IdP from `allowed`, or deleting an
  `ExternalIdentityProvider` cuts off active consumers. Rejecting these changes
  by default prevents accidental outages when an admin or operator misses active
  subscriptions.
- An override provides an explicit escape hatch for emergencies (such as a
  compromised IdP). Once allowed, controllers immediately block affected
  subscriptions and remove their external access while keeping platform IdP
  access intact (ADR 0023, ADR 0024).
- This decision introduces an explicit exception to controlplane ADR 0007 for
  `Zone` and `ExternalIdentityProvider` validating webhooks, because preventing
  accidental cross-team outages outweighs the cross-resource webhook check (and
  existing controlplane webhooks already depart from ADR 0007 in practice).
  Rover applies still follow ADR 0007 (Question 1 Option C).

This ADR extends and replaces the runtime decision of ADR 0019 (Option D):
removal and deletion stay blocked by default while in use, but can be forced
via an override that revokes external access immediately.

## Options considered

- **Rover apply:** Reject the Rover, reject only new conflicts, accept and
  block conflicting resources (chosen), or reject the zone change.
- **Exposure conflicts:** Block subscribers only, issue warnings, reject the
  apply, or block the exposure (chosen).
- **Zone and IdP removal:** Keep access, remove access, reject while in use,
  or reject while in use with an override. The decision depends on the
  type of change.

### Question 1: Does a Rover apply fail because of a zone setting?

Scenario: Zone `zone-a` disables `ExternalInboundIdp` after a provider applied a
Rover with `security.externalInboundIdentityProviders.allowed: true` on
`/billing/v1`. Later, the provider changes an unrelated setting on `/orders/v1`
and re-applies.

| Option                                        | Behavior                                                                                          | ADR 0007 |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------- | -------- |
| **A. Reject whole Rover**                     | Every apply fails until the provider removes the opt-in, even for unrelated edits.                | Violates |
| **B. Reject only new conflicts (ratcheting)** | Fails only if the apply changes a conflicting field; warns otherwise.                             | Violates |
| **C. Accept apply, block resources**          | Apply succeeds. Controllers mark conflicting resources `Blocked` and record the reason in status. | Follows  |
| **D. Reject the zone change**                 | The zone change fails while any Rover in the zone uses the feature.                               | Violates |

### Question 2: How does the provider learn an exposure cannot accept?

Scenario: With Question 1 Option C, an exposure apply succeeds in two cases
where the exposure cannot accept subscriptions with an external inbound IdP:

- **Case 1 (inherited zone default + unsupported exposure):** The exposure zone
  sets `allowedByDefault: true`, and an exposure without `allowed: false` has a
  setting that does not support External Inbound IdPs yet (in Milestone 1:
  `visibility` other than `Zone`, or provider failover; auto-approval and
  trusted teams are supported per ADR 0021).
- **Case 2 (explicit opt-in + disabled feature):** The exposure sets
  `security.externalInboundIdentityProviders.allowed: true`, but its zone
  disables `ExternalInboundIdp`.

| Option                          | Exposure status                | Provider feedback                                   | Runtime & side effects                                                                                                                                                                                                                  | ADR 0007 |
| ------------------------------- | ------------------------------ | --------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- |
| **A. Subscribers only**         | Ready                          | None (only subscriptions are blocked)               | Existing routes keep working; misconfiguration stays hidden until someone subscribes.                                                                                                                                                   | Follows  |
| **B. Status and apply warning** | Ready (with warning condition) | Status message + apply warning                      | Existing routes keep working; external IdP subscriptions are blocked.                                                                                                                                                                   | Follows  |
| **C. Reject the apply**         | Apply fails                    | Apply error (like events, files, consumer failover) | In Case 1, defeats ADR 0024's zero-touch zone opt-in.                                                                                                                                                                                    | Violates |
| **D. Block the exposure**       | `Blocked` (with reason)        | Status shows `Blocked` + reason                     | Existing routes keep working. All subscriptions to the exposure (including the platform IdP) and any updates pause until fixed. Turning on `allowedByDefault: true` blocks all incompatible exposures in the zone unless they set `allowed: false`. | Follows  |

### Question 3: What happens to subscriptions after a zone or IdP removal?

Scenario: A subscriber actively calls an API using `partner-a` in
`security.externalInboundIdentityProviders` (platform IdP access also keeps
working, per ADR 0024). Then an admin or operator makes one of three changes:

- **Change 1 (`allowedByDefault: false`):** The exposure zone stops opting in
  exposures by default.
- **Change 2 (`ExternalInboundIdp` disabled):** The subscriber zone disables the
  feature.
- **Change 3 (IdP removed or deleted):** The subscriber zone removes `partner-a`
  from `allowed`, or an operator deletes `ExternalIdentityProvider` `partner-a`.

| Option                                           | Apply / delete behavior                                                                                                                                                         | Effect on active subscriptions                                                                                                | ADR 0007                   |
| ------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- | -------------------------- |
| **A. Block, keep access**                        | Zone/IdP change succeeds.                                                                                                                                                       | Subscriptions become `Blocked`; external access keeps working until changed or removed (matches ADR 0019 apply-time Option B). | Follows                    |
| **B. Block, remove access + admission warnings** | Zone/IdP change succeeds. Validating webhooks return **warnings** listing affected zones and subscriptions; admins preview impact with `kubectl apply/delete --dry-run=server`. | Subscriptions become `Blocked` and external access is removed immediately. Platform IdP access keeps working (ADR 0023, ADR 0024).      | Follows                    |
| **C. Reject while in use (ADR 0019 Option D)**    | Validating webhooks reject the change while any subscription uses the feature or IdP (or a zone allowlist references a deleted IdP).                                            | No change until every team cleans up first. Prevents fast removal of a compromised IdP.                                       | Violates                   |
| **D. Reject while in use, with override**        | Validating webhooks reject by default and allow the change when an override opted-in. Once allowed, controllers enforce Option B.                                               | Same as C by default; same as B with the override.                                                                            | Violates (needs exception) |

## Consequences

- **Safe by default, forced revocation in emergencies:** Admins and operators
  cannot accidentally cut off consumers. To revoke a compromised IdP
  immediately, they apply the override instead of waiting for
  subscribers to update their Rovers.
- **Explicit ADR 0007 exception:** Checking subscriptions and zone allowlists in
  validating webhooks deviates from controlplane ADR 0007 and must be recorded
  as an explicit exception.
- **Generic, non-sticky override:** The override is generic rather than scoped
  to a specific IdP or feature. It must apply only to the forced operation and
  leave no persistent state that could silently bypass checks on later
  operations without an override.
- **Enabling `allowedByDefault: true` needs preparation:** Turning on
  `allowedByDefault` immediately blocks every exposure in the zone with an
  unsupported setting (currently `visibility` other than `Zone` or provider
  failover) and pauses all subscriptions to those exposures. Providers must set
  `security.externalInboundIdentityProviders.allowed: false` or change the
  exposure first. Once cross-zone support lands after Milestone 1 (ADR 0024),
  `visibility` will no longer conflict.
- **Implementation updates:** Controllers must block conflicting exposures (not
  only subscriptions), and implement Option B (remove external `ConsumeRoute`
  access for Changes 2 and 3 while leaving the subscriber's platform IdP
  consumer and access untouched) to handle forced removals and webhook race
  conditions. Both the `Zone` validating webhook and a new validating webhook on
  `ExternalIdentityProvider` `DELETE` must reject in-use removals unless the
  override is requested.
