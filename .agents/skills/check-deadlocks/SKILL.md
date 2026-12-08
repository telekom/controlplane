---
name: check-deadlocks
description: Use when a change touches readiness checks, child cleanup, Delete handlers, finalizers or migration-mode gating, or when asked whether controllers can deadlock or stay blocked.
---

# Check Deadlocks

Controllers wait on each other through Ready conditions, child lists and
finalizers. With Migration Mode (`common/pkg/changeset`), a backend write can
be blocked until a human approves it, so an object can stay `Ready=False`
indefinitely. This skill builds the **wait-for graph** of the affected kinds
and checks it for the four failure patterns below.

The check is advisory: report findings, fix nothing unless asked.

## Edges

Every edge is `A -> B`: A cannot finish until B does something. Record each
with the `path:line` that creates it. Follow helpers into their bodies: a
getter that calls `condition.EnsureReady` is a readiness edge even if the
handler never names it.

| Edge | A waits until B… | Typical code in A's handler |
| --- | --- | --- |
| **ready** | has `Ready=True` | `condition.EnsureReady(b)`, `IsReady(b)`, `c.AllReady()` after `CreateOrUpdate(b)`, `Get…ByRef(…, true)`, getters such as `util.GetEventConfigForZone` |
| **exists** | has written a status field | `if b.Status.Route == nil { … NotReady … }` |
| **includes** | lists A in its status | `slices.Contains(route.Status.Consumers, …)` |
| **delete-needs** | still exists (A's `Delete` reads it) | `Delete` calls `Get` on B and fails when it is gone |
| **delete-waits** | is gone (A's `Delete` lists B) | `Delete` returns an error while dependants exist |

One more edge is not a wait but closes cycles under a gate:

- **feeds**: B's desired backend state is computed from A's existence, such as
  a Route's `acl` allow-list built from every ConsumeRoute. With the gate, B
  stays blocked until every A that feeds it exists, so `feeds` acts as
  `B -> A`.

A **gate** is any handler whose backend writes run through `changeset.Run`. A
gated object goes `Ready=False` (reason `Blocked`) on an unexpected diff and
leaves it on approval or when its diff disappears.

## Steps

1. **Scope.** List the kinds in question: those of the change, or those named
   by the user. Add every kind one edge away (the parents that wait on them
   and the children they wait on) until no new kind appears. Done when every
   kind with an edge to or from the scope is listed.
2. **Graph.** For each kind, read its handler's `CreateOrUpdate` and `Delete`,
   its controller's `For`/`Owns`/`Watches` and their predicates, and record
   every edge from the table with `path:line`. Done when every `EnsureReady`,
   `IsReady`, `AllReady`, `Cleanup`, `CleanupAll`, `Delete` and status read in
   those handlers is either an edge or noted as irrelevant.
3. **Patterns.** Check every edge against all four patterns below and the
   two wake-up checks. Done when each pattern has a verdict for the scope.
4. **Report** as below.

## Patterns

### P1 Cycle

A path that leads from a kind back to itself. Under a gate, a cycle is a
**deadlock** when unblocking needs an input that only arrives after the
blocked object is Ready, so the only approval available is a destructive one.

> If ApiExposure waited for its Route (`ready`), ApiSubscription waits for
> ApiExposure (`ready`), and the Route's `acl` is fed by the ConsumeRoutes
> that ApiSubscription creates (`feeds`), the cycle is closed: the Route
> blocks on the missing consumers, and approving it removes them from Kong.
> Today it is open: `ApiExposureHandler.CreateOrUpdate` sets Ready without
> reading its Routes. Report such a load-bearing gap as an invariant to keep.

### P2 Cascade

One blocked object turns many unrelated objects `Ready=False` through `ready`
edges. Not a deadlock, but it hides real failures and multiplies approvals.
Count the fan-out.

> One blocked Route makes its EventConfig not Ready (`AllReady`), which blocks
> every EventExposure, EventSubscription and proxy EventConfig of the zone.
> One new ConsumeRoute changes a Route's `acl`; the blocked Route turns every
> ConsumeRoute, and so every ApiSubscription of the API, not Ready.

### P3 Resurrection

A parent deletes a child (`Cleanup`, `CleanupAll`, explicit `Delete`), the
gate blocks the backend delete, the child stays Terminating, and the parent
later `CreateOrUpdate`s the same name. A terminating object only runs
`Delete`, so it never becomes Ready again. The only built-in exit is
approving the delete, which removes something still wanted. The safe exit is
removing the finalizer: the backend entity stays and the recreated object
adopts it. Look for children named deterministically and deleted on a
condition that can flip back.

> EventSubscription deletes its Subscriber when no EventExposure is found;
> ApiExposure's `CleanupStaleRoutes` deletes a zone's proxy Route when its last
> subscriber leaves; Application's `CleanupAll` deletes a failover Consumer.
> The last one is silent: Application never reads its Consumers' Ready state.

### P4 Teardown race

A child's `Delete` needs its provider (`delete-needs`), but the provider's
`Delete` does not wait for the child (no `delete-waits`). Once the provider is
gone, the child's finalizer can never be removed: a real deadlock that exists
without a gate, which a blocked delete widens from milliseconds to the time
an approval takes.

> `SubscriberHandler.Delete` needs the EventStore; `EventStoreHandler.Delete`
> returns at once. `RouteHandler.Delete` needs a Ready Gateway;
> `GatewayHandler.Delete` returns at once. `PublisherHandler.Delete` does it
> right: it waits while Subscribers reference it.

### Wake-ups

- **Event reach.** Every wait must be re-checked when B changes the field A
  waits on: a watch whose predicate passes that change (status changes do not
  change the generation, so `GenerationChangedPredicate` drops them), or a
  requeue. Blocked errors and successful reconciles requeue with jitter in
  `common/pkg/controller`; a handler that returns `nil` while waiting relies
  on that.
  > `RouteRelevantForConsumeRoutePredicate` passes Ready and
  > `Status.Consumers` changes. ApiExposure watches Routes with
  > `GenerationChangedPredicate`, which is harmless only because it never
  > reads their Ready state.
- **Approval reach.** The approval is an annotation on the gated object. Any
  parent mutator that replaces the object's annotations wipes it. Mutators
  that replace only labels and spec keep it, because `CreateOrUpdate` reads
  the object first.

## Report

```md
## Deadlock check: <scope>

| # | Pattern | Verdict | Path | Evidence | Exit |
| --- | --- | --- | --- | --- | --- |
| 1 | P4 Teardown race | deadlock | Route -> Gateway | gateway/internal/handler/route/handler.go:159 | remove finalizer |

### Invariants to keep
- <open cycle that one added edge would close, with the edge that must not be added>
```

Verdicts: **deadlock** (no exit without a destructive approval or a manual
finalizer removal), **stall** (resolves on approval or when inputs arrive),
**cascade** (fan-out count), **safe**. Every finding cites `path:line`.

Worked examples with the full traces: [EXAMPLES.md](./EXAMPLES.md).
