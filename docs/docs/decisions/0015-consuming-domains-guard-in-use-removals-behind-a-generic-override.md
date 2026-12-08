---
title: "Consuming domains guard in-use removals behind a generic override"
status: proposed
date: 2026-12-11
origin: authored
domains: [api, admin, identity, common]
governs:
  - "api/cmd/main.go"
  - "api/internal/controller/**"
  - "api/internal/handler/**"
  - "admin/internal/webhook/**"
  - "common/pkg/config/**"
---

## Context

Some administrative changes remove shared configuration while active consumers still rely on it. The first case is External Inbound Identity Providers: disabling `ExternalInboundIdp` on a Zone, removing an identity provider from a Zone allowlist, or deleting an `ExternalIdentityProvider` cuts off active API subscriptions.

[ADR-0007](./0007-validation-runs-in-the-schema-first-then-the-webhook.md) puts mutable cross-resource checks in controllers rather than admission webhooks. Without an admission check, an accidental Zone edit or deletion immediately breaks traffic across teams. Operators still need an emergency escape hatch, such as revoking a compromised identity provider, because `kubectl` cannot bypass validating webhooks.

[ADR-0001](./0001-layers-see-only-the-api-module-of-the-layer-below.md) also prevents `admin` and `identity` from depending on `api`, so neither domain can inspect `ApiSubscription` resources directly.

## Decision

As an explicit exception to [ADR-0007](./0007-validation-runs-in-the-schema-first-then-the-webhook.md), validating webhooks reject removals that cut off active consumers unless a generic override annotation is set. The first implementation covers only External Inbound Identity Provider removals (`Zone` updates disabling `ExternalInboundIdp` or dropping an allowlist entry, and `ExternalIdentityProvider` deletions).

```mermaid
flowchart LR
    Op["Zone update or<br/>IdP delete"] --> W["api validating<br/>webhook"]
    W -->|"in use,<br/>no override"| Rej["Reject with<br/>affected list"]
    W -->|"unused or<br/>override matches"| Allow["Allow with<br/>warnings"]
    Allow --> Ctrl["ApiSubscription<br/>controller"]
    Ctrl -->|"remove only<br/>disallowed IdP"| Block["Block sub,<br/>keep other IdPs"]
```

- **Placement follows [ADR-0001](./0001-layers-see-only-the-api-module-of-the-layer-below.md).** The consuming domain hosts the webhook. Here, `api` validates `Zone` updates and `ExternalIdentityProvider` deletions, reusing its dependencies, RBAC, and cache. `admin` and `identity` gain no upward dependencies.
- **Generic override annotation.** One platform-wide annotation (`cp.ei.telekom.de/force-apply`) carries a comma-separated list of targets being removed, such as identity provider names or `ExternalInboundIdp`. A generic key stays reusable across future guards, while naming targets keeps a leftover GitOps annotation from bypassing later unrelated removals.
- **Warnings and dry-run.** A rejection lists affected zones and subscriptions and the required annotation. An overridden request returns warnings listing affected resources, making server-side dry-run an impact preview. Controllers never strip the annotation, avoiding GitOps sync loops.
- **Indexed reads and controller enforcement.** Webhook lookups use field indexes in `api/internal/index` per [ADR-0008](./0008-resources-are-listed-only-through-selectors.md). Because overrides and cache races still let conflicting changes land, `ApiSubscription` reconciliation blocks the subscription and removes access only for the disallowed identity provider, keeping other valid external identity providers and the zone's identity provider working.

## Options considered

- **Consuming-domain webhook with generic scoped override** (chosen): respects ADR-0001 layering, blocks accidental outages, supports emergency revocation, and limits sticky GitOps bypasses.
- **Webhooks in `admin` and `identity`**: violates ADR-0001 with upward dependencies into `api`, and forces a webhook server and `ApiSubscription` cache onto `identity`.
- **Controller-only blocking with warnings**: follows ADR-0007 strictly, but gives no accidental-removal guard when operators skip dry-run.
- **Boolean or feature-specific annotation**: a leftover `"true"` in Git silently disables future guards on the same Zone; feature-specific keys multiply annotation names.

## Consequences

- `api` needs standard webhook TLS flags, kustomize webhook and cert-manager manifests, and port 9443 in deployment charts. With `failurePolicy: Fail`, `api` downtime blocks guarded `Zone` updates and `ExternalIdentityProvider` deletions unless narrowed with `matchConditions`.
- Deleting an in-use `ExternalIdentityProvider` takes two steps (annotate with its name, then delete), because Kubernetes `DELETE` admission carries only the stored object.
- Anyone with update permission on `Zone` or `ExternalIdentityProvider` can set annotations, so the override is an accident guard, not a separate privilege boundary.
