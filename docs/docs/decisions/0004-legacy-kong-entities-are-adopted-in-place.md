---
title: "Legacy Kong entities are adopted in place"
status: proposed
date: 2026-11-20
origin: authored
domains: [gateway, event]
governs:
  - "gateway/pkg/kong/client/discovery.go"
  - "gateway/pkg/kong/client/ownership.go"
  - "gateway/pkg/kong/client/located_entity.go"
  - "gateway/pkg/kong/client/plugin_discovery.go"
  - "gateway/pkg/kong/legacy/**"
  - "event/internal/handler/util/naming.go"
evidence:
  - https://github.com/telekom/controlplane/pull/816
---

## Context

When a Gateway gets a name prefix, its Routes' Kong entities need new names. Kong already holds them under older names: the legacy operator named them `<realm>.<name>`, and the Gateway operator used to name them `<name>`. Traffic flows through these entities, and consumers, plugins and metrics refer to their Kong IDs.

Before the prefix, environments with the same Route name shared one Kong entity and recorded the same ID. An old name or a stored ID therefore does not prove that an entity belongs to a Route.

## Decision

The Gateway operator finds each existing entity and renames it in place, so its Kong ID stays the same. It only takes over an entity that belongs to the Route.

```mermaid
flowchart LR
    L["Legacy operator<br/>bond.orders"] --> O{"Owned by<br/>this Route?"}
    G["Gateway operator<br/>orders"] --> O
    O -->|yes| N["Renamed to<br/>bond--orders"]
    O -->|no| S["Skipped or<br/>blocked"]
```

- The lookup tries a fixed order of candidates, from the stored ID to the legacy names. An entity tagged for another environment or Route is skipped.
- The legacy naming scheme is configuration, not code.
- Event Routes are named after their legacy base names, such as `horizon-events`, so their entities are found.

The lookup order and the conflict rules are described in [Migrating Kong entities](../architecture/gateway-realm-migration.mdx#discovery-chain).

## Options considered

- **Rename in place** (chosen): references to the Kong IDs keep working, and traffic is never without a route.
- **Create new entities and delete the old ones**: new Kong IDs would break references, and a failed switch would leave traffic without a route.
- **Block on an ID that another Route claims**: these IDs are left over from before the prefix and would block the Route forever.

## Consequences

- The legacy operator must stop writing a Route before the Gateway operator takes it over. A route it recreates later under its old name is not detected.
- Deleting a Route checks once more per service whether another route still uses it.
