---
title: "Environments on a shared Kong share one consumer per client ID"
status: proposed
date: 2026-12-09
origin: authored
domains: [gateway]
governs:
  - "gateway/pkg/kong/client/consumer.go"
  - "gateway/pkg/kong/client/plugin/iprestriction.go"
  - "gateway/pkg/kong/client/plugin/jwt.go"
  - "gateway/internal/handler/consumer/handler.go"
  - "gateway/internal/features/feature/iprestriction.go"
evidence: []
---

## Context

Several environments share one Kong ([ADR-0003](./0003-environments-share-a-kong-through-a-name-prefix-per-gateway.md)). Routes are kept apart by the Gateway's name prefix, but consumers are not. A Kong consumer is named after the client ID alone, so an Application with the same client ID in two environments maps to one Kong consumer. When one environment deletes it, the other loses it too, along with its plugins and group membership. Each environment also overwrites the consumer's `env--` tag with its own.

Every environment has its own identity realm, so a client ID is unique only inside its realm. Client IDs cannot carry an environment prefix. Kong finds the consumer for a request by comparing the token's `azp` claim, the bare client ID, with the consumer's `custom_id`. A prefixed consumer name would therefore never match, and every request would fail with 401.

## Decision

All environments on a shared Kong use one Kong consumer per client ID. Each environment that uses the consumer marks itself on it with its `env--<environment>` tag.

```mermaid
flowchart LR
    B["Environment bond<br/>team--app"] -->|env--bond| C["Kong consumer<br/>team--app"]
    X["Environment cit2<br/>team--app"] -->|env--cit2| C
    C --> RB["Route<br/>bond--orders"]
    C --> RX["Route<br/>cit2--orders"]
```

- An environment adds its own tag and keeps the tags of the others.
- When an environment removes its consumer, it removes its tag and the plugins it owns. The Kong consumer is deleted only when no `env--` tag is left.
- Environments stay isolated through their Routes. Each Route trusts only the issuers of its own realm, so a token from another realm is rejected before the shared consumer matters.
- Everything that differs per environment is bound to a Route, which carries the prefix. IP restriction is the one plugin that was bound to the consumer alone. It moves to route-and-consumer bindings, as consumer rate limits already have.

## Options considered

- **One shared consumer per client ID** (chosen): token matching, Keycloak and the `jwt-keycloak` plugin stay unchanged, and the cross-environment delete goes away.
- **Prefix client IDs with the environment**: not possible, because client IDs belong to the realm of their environment and must stay as they are.
- **One consumer per environment, matched through an extra token claim**: identity would have to add a mapper with `<realm>--<clientId>` to every client, in every realm, before any consumer could be renamed.
- **One consumer per environment, matched by a patched `jwt-keycloak` plugin**: the gateway image would have to carry a fork that builds the match key from the prefix and `azp`.

## Consequences

- Kong has no conditional write. If one environment deletes the consumer at the moment another adds its tag, the consumer can disappear briefly. The next reconcile of the other environment recreates it.
- Plugins bound to the consumer alone must stay identical in every environment. A new per-environment consumer setting must be bound to a Route.
- Consumer metrics and logs in Kong cannot tell environments apart by consumer; they need the Route.
- The mesh consumer `gateway` is shared in the same way.
