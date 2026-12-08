# Worked examples

Traces from the Migration Mode review of the pubsub, event, api and gateway
domains. Each shows the edges found, the pattern and the verdict. Symbols are
named instead of line numbers; look them up before citing.

## 1. Open cycle: API access list (P1, safe with an invariant)

Kinds: ApiExposure, ApiSubscription, ConsumeRoute, Route.

| Edge | Kind | Where |
| --- | --- | --- |
| ApiSubscription -> ApiExposure | ready | `ApiSubscriptionHandler.CreateOrUpdate`: `condition.EnsureReady(apiExposure)` |
| ApiSubscription -> ApiExposure | exists | `apiExposure.Status.Route == nil` → "Waiting for ApiExposure to create the route" |
| ApiSubscription -> ConsumeRoute | ready | `scopedClient.AllReady()` after `CreateConsumeRoute` |
| ConsumeRoute -> Route | ready, includes | `ConsumeRouteHandler.CreateOrUpdate`: Route ready and `Status.Consumers` contains it |
| Route -> ConsumeRoute | feeds | `RouteHandler` lists every ConsumeRoute of the Route into the `acl` plugin |
| ApiExposure -> Route | none | `ApiExposureHandler.CreateOrUpdate` sets Ready after `CreateOrUpdate` of its Routes without reading their Ready state |

During the takeover the legacy `acl` allow-list holds every consumer, the
desired one only those with a ConsumeRoute, so the Route is blocked. Each
ApiSubscription still passes ApiExposure, creates its ConsumeRoute, and the
diff shrinks; once every legacy consumer has one, the Route unblocks without
approval. Consumers that never get a ConsumeRoute keep it blocked: a stall
needing a human decision.

Verdict: **safe**, with the invariant *ApiExposure must not wait for its
Routes' Ready state*. One `AllReady()` there closes the cycle and the only
approval left removes live consumers from Kong.

## 2. Zone cascade: Event (P2, cascade)

| Edge | Kind | Where |
| --- | --- | --- |
| EventConfig -> Route, Consumer, Client, EventStore | ready | `EventConfigHandler.CreateOrUpdate`: `c.AllReady()` |
| EventExposure -> EventConfig | ready | `util.GetEventConfigForZone` calls `condition.EnsureReady` |
| EventExposure -> SSE Route | ready | `EventExposureHandler.CreateOrUpdate`: `c.AllReady()` |
| EventSubscription -> EventExposure | ready | `condition.EnsureReady(exposure)` |
| proxy EventConfig -> target EventConfig | ready | `util.GetEventConfigForZone(targetZone)` |
| local EventConfig -> other EventConfigs | none | `listMeshPeerZones` lists them without a Ready check |

No back edge exists: the Routes' allow-lists come from `DefaultConsumers` in
their own spec (`shared_route.go`), not from subscriptions, so `feeds` never
points back at an Event kind. One blocked Route still turns the EventConfig
not Ready and with it every EventExposure, EventSubscription and proxy
EventConfig of the zone.

Verdict: **cascade** (zone-wide, plus proxy zones). Mitigation: migrate one
zone at a time, target zones before their proxies.

## 3. Resurrection: Subscriber (P3, stall that needs a destructive approval)

1. `EventSubscriptionHandler.CreateOrUpdate` finds no EventExposure and calls
   `c.Cleanup(ctx, &pubsubv1.SubscriberList{}, …)`.
2. `SubscriberHandler.Delete` plans the backend delete; the gate blocks it;
   the Subscriber stays Terminating with `status.migration`.
3. The EventExposure appears. `createSubscriber` runs `CreateOrUpdate` on the
   same name (`NormalizeNameValue(obj.Name)`): the update lands on the
   terminating object, whose controller only runs `Delete`.
4. The EventSubscription waits on `AllReady()` forever.

Exits: approving the delete removes the live Horizon subscription (delivery
gap, then a new create). Removing the finalizer deletes only the Kubernetes
object; the recreated Subscriber gets the same deterministic ID
(`GenerateSubscriptionID`) and adopts the subscription in place.

Same shape: ApiExposure `CleanupStaleRoutes` for proxy Routes, EventConfig
`CleanupAll` for per-peer callback Routes, Application `CleanupAll` for
failover Consumers (silent: Application does not read Consumer readiness).

## 4. Teardown race: EventStore and Gateway (P4, deadlock)

| Child `Delete` needs | Provider `Delete` |
| --- | --- |
| `SubscriberHandler.Delete` → `util.GetEventStore` fails when gone | `EventStoreHandler.Delete` returns `nil` |
| `RouteHandler.Delete`, `ConsumerHandler.Delete` → `GetGatewayByRef(…, true)` | `GatewayHandler.Delete` returns `nil` |
| `SubscriberHandler.Delete` → Publisher | `PublisherHandler.Delete` returns a retryable error while Subscribers reference it (correct) |

When a provider goes first, the child's `Delete` fails on every reconcile and
its finalizer stays. Without a gate the window is milliseconds; with a
blocked delete it is the time until approval.

Verdict: **deadlock**. Fix: the provider's `Delete` waits for its dependants,
as `PublisherHandler.Delete` does.

## 5. Wake-ups

- ConsumeRoute watches Routes with `RouteRelevantForConsumeRoutePredicate`,
  which passes Ready flips and `Status.Consumers` changes: the wait is
  re-checked.
- ApiExposure watches Routes with `GenerationChangedPredicate`, which drops
  status changes; harmless only while ApiExposure does not read Route Ready.
- Subscriber's `For` has no inner predicate in `cc.Count`, so an approval
  annotation already triggers a reconcile. Adding
  `changeset.ApprovalChangedPredicate()` there would AND it in and drop every
  other event.
- Event and Spectre mutators replace labels and spec of Subscribers and
  Routes but never annotations, so an approval survives their reconciles.
