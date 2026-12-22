---
title: "External inbound IdPs use a fixed token validation policy"
status: accepted
date: 2026-12-11
origin: authored
domains: [gateway, identity, rover]
---

## Context

The gateway validates tokens from an external IdP. Some validation rules could
be configurable. The `aud` check is covered by a separate concept, where the
target state fixes the inbound `aud` to the gateway ID.

The original concept defines optional fields next to the issuer on the exposure:

- `algorithms`: accepted signing algorithms. Default `RS256`, `RS384`, `RS512`,
  `ES256`, `ES384`, `ES512`.
- `clockSkewSeconds`: tolerance for `exp` and `nbf`. Default 60, range 0 to 600.
- `matchMode`: `exact` only. `prefix` and `template` (multi-tenant Entra ID with
  `{tid}`) are placeholders for later.

Some thoughts:

- Each field is a property of the IdP, not of the API. If it is configured on
  the exposure, two exposures with the same IdP can have different rules.
- Every configurable field needs admission checks, a plugin change and
  documentation.
- The defaults already match the original proposal for `algorithms` and
  `matchMode`.

## Decision

Chosen option: "No configurable fields".

## Options considered

- **No configurable fields** (chosen)
- **Fields on the IdP entry (operator-owned)**
- **Fields on the exposure (provider-owned)**

### No configurable fields

- The gateway uses fixed rules for all IdPs: the fixed algorithm set, exact
  issuer match, and no clock skew (0 seconds).
- An IdP that needs a different rule (for example PS256, or multi-tenant Entra
  ID) cannot be used until the platform adds support.

### Fields on the IdP entry (operator-owned)

- The fields are part of the stored IdP (ADR 0018), next to `issuers` and
  `clientIdClaim`.
- The platform operator sets them once per IdP. All exposures that use the IdP
  get the same rules.
- Providers cannot weaken the validation.

### Fields on the exposure (provider-owned)

- As in the original proposal: the provider sets the fields per exposure.
- Most flexible for providers.
- Providers can weaken the validation, for example with a large clock skew.
- The same IdP can be validated differently on two routes of one gateway.
