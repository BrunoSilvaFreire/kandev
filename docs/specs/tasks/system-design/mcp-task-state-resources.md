---
status: draft
system: tasks
requirements: []
---

# MCP task-state resources and push subscriptions

## Purpose and boundaries

Kandev exposes itself to agents over MCP today as a **tools-only** server: an
agent learns about a task's state only by calling a tool, and the server has no
way to tell the agent anything unsolicited. This design adds the MCP
**resources** capability so an agent can `resources/read` a task's live state and
`resources/subscribe` to be notified when it changes, over the standard
`notifications/resources/updated` push.

This design owns the technical contract for that channel. It does **not** own:

- The task state data itself (owned by the [task system](../README.md); the read
  path reuses `mcp.get_task_health` unchanged).
- Agent-turn dispatch. An MCP notification is a URI-only hint and starts no
  agent turn; waking an idle agent remains `message_task_kandev` (prompt
  dispatch). This is a deliberate non-goal (see Decisions).
- Workspace authorization rules. This design *applies* the existing
  `authz.ResolveWorkspace` rule and the `internal/mcp/scope` identity derivation;
  it does not change them.

The acceptance criteria for this fork feature are carried by the task brief and
recorded in the Spike report (§4). There is no dedicated requirement document;
they are reproduced here as AC-1..AC-7 so this design has stable identifiers to
map against.

## Requirement mapping

| Acceptance criterion | Design section |
| --- | --- |
| AC-1 declare `resources` capability, keep `tools` intact | [Capability and resource registration](#capability-and-resource-registration) |
| AC-2 `resources/list` + `resources/templates/list` expose task resources | [Capability and resource registration](#capability-and-resource-registration) |
| AC-3 `resources/read` returns state/step/gate/questions/last-activity | [Read path](#read-path) |
| AC-4 subscribe/unsubscribe + update on state change, step move, pending question, completion/failure | [Subscription registry](#subscription-registry), [Delivery](#delivery) |
| AC-5 subscribers only receive visible tasks; refusal names the rule | [Authorization and refusal](#authorization-and-refusal) |
| AC-6 bounded delivery, never blocks the orchestrator | [Delivery](#delivery), [Failure and recovery](#failure-and-recovery) |
| AC-7 tools-only clients keep working | [Capability and resource registration](#capability-and-resource-registration) |

## Current architecture (verified)

Two MCP servers, in two processes, share one implementation package
(`internal/mcp/server`, the `Server` type and `newServerWithProfile`):

- **External** — `mcpserver.NewExternal` (`internal/backendapp/helpers.go`), mounted
  at `/mcp`, `/mcp/sse`, `/mcp/message`. Clients authenticate with a PAT; the
  identity is on the request context. Dispatches to the backend in-process via
  `DispatcherBackendClient` (`internal/mcp/server/dispatcher_backend_client.go`).
- **In-session** — `mcpserver.NewWithProfile` (`cmd/agentctl/main.go`), one
  instance per task session. No credential travels with the stream. Dispatches
  to the backend over the agent stream via `ChannelBackendClient`
  (`internal/mcp/server/backend_client.go`), and every dispatch is task-scoped by
  `taskScopedMCPHandler` (`internal/agent/runtime/lifecycle/mcp_identity.go`).

Both are constructed with `server.WithToolCapabilities(true)` only
(`internal/mcp/server/server.go:286`); `resources/*` methods currently return
`-32601 "resources not supported"`.

mcp-go `v1.0.0-beta.1` (pinned upstream, **no** `replace` in `apps/backend/go.mod`)
already implements the MCP side: `WithResourceCapabilities(subscribe,
listChanged)`, `handleReadResource` (template matching), `handleSubscribe` /
`handleUnsubscribe` / `handleSubscriptionsListen`, and
`SendNotificationToSpecificClient(sessionID, method, params)`.

The server→client push transport is already exercised in production for
`notifications/tools/list_changed`: backend `Manager.SetPluginToolsForAllExecutions`
(`internal/agent/runtime/lifecycle/manager_launch.go:2682`) → `Client.SetPluginTools`
(`internal/agent/runtime/agentctl/client.go:503`, `PUT /api/v1/mcp/plugin-tools`) →
agentctl `Server.handleSetPluginTools` (`internal/agentctl/server/api/server.go:386`)
→ `SetTools` → `tools/list_changed`. This design reuses that exact shape for
`notifications/resources/updated`.

Task state events are published on the synchronous in-process event bus
(`internal/events/bus/memory.go:162-179`): `task.state_changed`
(`internal/task/service/service_events.go:459`) and `task.moved` (`:897`). Both
fire on a move; `task.moved` is outside the per-task publication queue, so the
two have no guaranteed relative order.

## Components and responsibilities

New and changed components, all in `apps/backend/`:

| Component | File(s) | Responsibility |
| --- | --- | --- |
| MCP resource surface | `internal/mcp/server/server.go`, new `internal/mcp/server/resources.go` | Enable capability, register `tasks://` template + board resource, register read handler, own the `sessionID → set(uri)` registry, own `NotifyResource`. |
| Subscription interceptor (refusal) | new `internal/mcp/server/subscription_interceptor.go` | Wrap the transport handlers; validate URI form and authorize subscribe before delegating; return the named JSON-RPC refusal. |
| Resource authorizer | new `internal/mcp/server/resource_authorizer.go` (interface + two impls) | `AuthorizeSubscribe(ctx, uri) error`. External impl uses identity-on-ctx; in-session impl forwards to the backend. |
| Backend subscribe authorization action | new `internal/mcp/handlers/resource_subscribe.go` | `mcp.resource.authorize_subscribe` action: task-scoped, resolves the task from the URI, applies `authz.ResolveWorkspace`, returns allow/deny. |
| agentctl notify endpoint | `internal/agentctl/server/api/server.go` | `POST /api/v1/mcp/resource-notify` → `mcpServer.NotifyResource(uri)`. |
| agentctl notify client | `internal/agent/runtime/agentctl/client.go` | `NotifyResource(ctx, uri)` — fire-and-forget HTTP POST. |
| Event broker | new `internal/mcp/resourcebroker/` | Subscribe to task events; enqueue into a bounded queue; drain + coalesce; deliver via the two sinks; metrics. |
| Wiring | `internal/backendapp/helpers.go`, `internal/backendapp/gateway.go` (or nearest service wiring) | Construct broker, inject authorizer into `NewExternal`, register the new action. |

## Data and contracts

### Resource URIs

- `tasks://{task_id}` — a resource **template** (`uriTemplate`), where `{task_id}`
  is a Kandev task UUID. `resources/read` returns the task-health payload.
- `tasks://board` — a concrete resource. `resources/read` returns the tasks the
  caller can see.

`resources/list` returns concrete resources (the `tasks://board` resource plus any
session-subscribed concrete `tasks://{id}`); `resources/templates/list` returns
the `tasks://{task_id}` template.

### `resources/read` payload

`tasks://{task_id}` wraps the existing `taskHealthResponse` unchanged
(`internal/mcp/handlers/task_health.go:330-341`) as `ResourceContents` text:

```text
uri:      tasks://<task_id>
mimeType: application/json
text:     {"task_id":…,"state":…,"current_step_id":…,"current_step":…,
          "sessions":[…],"gate":{…},"pending_questions":[…],
          "pending_question_count":…,"pending_questions_truncated":…,
          "transition_failure":…}
```

`tasks://board` returns `{"tasks":[{"task_id":…,"title":…,"state":…}]}` limited to
tasks the caller can see, via the existing scoped task-list path.

### Subscription registry shape

Fork-owned, in `internal/mcp/server`, per host:

```go
type subscriptionRegistry struct {
    mu sync.RWMutex
    // bySession maps MCP sessionID → subscribed resource URIs.
    bySession map[string]map[string]struct{}
}
```

Maintained by the subscribe/unsubscribe interceptor and cleared on
`AddOnUnregisterSession` (already wired at `server.go:317`). The registry is the
authorization boundary: it is only ever written through the authorized subscribe
path, and the broker never delivers outside it.

### Backend action

```go
// ws.ActionMCPResourceAuthorizeSubscribe = "mcp.resource.authorize_subscribe"
// payload: {"uri": "tasks://<task_id>"}
// response: {} on allow; ws error on deny (code NotFound, message naming the rule)
```

### Delivery contracts

- External: `Server.NotifyResource(uri)` iterates subscribed sessions and calls
  `SendNotificationToSpecificClient(sid, "notifications/resources/updated",
  &mcp.ResourceUpdatedNotificationParams{URI: uri})`.
- In-session: `Client.NotifyResource(ctx, uri)` does `POST
  /api/v1/mcp/resource-notify` with body `{"uri": uri}`; agentctl
  `handleNotifyResource` calls `mcpServer.NotifyResource(uri)`, which filters by
  its local registry.

The notification payload is URI-only (`mcp.ResourceUpdatedNotificationParams`
has exactly `URI`); a client must `resources/read` to learn what changed.

## Control flow

### Subscribe (external)

1. Client POSTs `resources/subscribe` to `/mcp`.
2. Interceptor parses the method; validates `tasks://{uuid}` form.
3. Authorizer resolves the PAT identity from ctx, reads the task, applies
   `authz.ResolveWorkspace`.
4. Denied → interceptor writes a JSON-RPC error (`RESOURCE_NOT_FOUND` legacy /
   `INVALID_PARAMS` modern) naming the rule, without delegating.
5. Allowed → record `sessionID → uri`, delegate to mcp-go (`EmptyResult`).

### Subscribe (in-session)

1. Agent's MCP client POSTs `resources/subscribe` to agentctl `/mcp`.
2. agentctl interceptor parses the method, then forwards
   `mcp.resource.authorize_subscribe {uri}` over the agent stream
   (`ChannelBackendClient.RequestPayload`).
3. Backend dispatches it under `taskScopedMCPHandler`: identity = task owner via
   `scope.Resolver`, then `authz.ResolveWorkspace` for the URI's task.
4. Denied → backend returns an error; agentctl interceptor frames it as the
   JSON-RPC refusal.
5. Allowed → agentctl records `sessionID → uri` locally and delegates.

### Delivery (both surfaces)

1. Broker subscribes to `task.state_changed`, `task.moved`, and the clarification
   signal (the `MessageAdded`→clarification predicate the notification service
   already uses).
2. Its handler maps the event to `uri = tasks://<task_id>` and enqueues
   `(taskID)` into a bounded channel. It does **no** I/O inline (the bus is
   synchronous).
3. A single worker drains the queue, coalesces duplicates, and for each URI:
   calls the external `Server.NotifyResource(uri)` and, per execution of the task
   (`ExecutionStore.ListExecutionsForTask`), `client.NotifyResource(uri)`.

## Failure and recovery

- **Bounded queue.** The broker queue is bounded (e.g. 1024 entries). A full
  queue drops the newest event and increments `mcp_resource_drop_total`; the
  publisher is never blocked, so task moves and every other `task.state_changed`
  consumer stay fast (AC-6).
- **Non-blocking send.** Delivery relies on mcp-go's existing 100-slot
  non-blocking notification channel (`server/session.go`); a dead peer cannot
  stall the worker. `Client.NotifyResource` uses a short timeout context so a
  wedged agentctl HTTP call cannot block the worker forever, and it reports how
  many subscribed sessions accepted the notification and how many were dropped
  so the broker can account for the loss instead of assuming a fan-out.
- **Unsubscribe is advisory.** mcp-go does not filter by URI; the fork re-checks
  the registry at every fan-out. Unsubscribing a URI stops delivery.
- **Coalescing by move identity.** A move publishes `task.state_changed` (only
  when the state actually changed) and then `task.moved`, both carrying the
  task's `step_transition_id` — an int64 ledger row identifier on the payload, which a
  JSON round-tripping bus delivers as a number — and it is unique per move. The worker treats the
  state change as the notification for the move and suppresses the paired
  `task.moved`, so one state-changing move yields one notification even when
  another synchronous subscriber delays the second publish arbitrarily — no
  wall-clock window is involved. A state change is never suppressed: a
  state-preserving move (which publishes only `task.moved`) followed by a real
  state change, and a second independent change in the same step visit, each
  notify. The asymmetry is deliberate at-least-once behaviour: if a reentrant
  publisher reorders the pair (`task.moved` before its state change), the client
  receives two notifications for that move rather than losing a change.
- **Surface scope.** Only the kanban task profile and the external endpoint
  advertise and serve resources. Office, Automation, configuration, and
  managed-conversation profiles neither declare the capability nor answer any
  `resources/*` method, and a session that switches surface stops serving and
  delivering (mcp-go has no runtime capability removal, so the transport
  wrapper enforces the same refusal such a server returns).
- **Streamable HTTP idle clients** drop notifications between requests (mcp-go
  behavior); this is a documented transport property, not a fork bug. SSE and an
  actively-streaming client receive immediately.
- **No persistence.** Subscriptions are in-memory and die with their host. A
  restart clears them; no migration, no recovery. This is a non-goal.

## Persistence

None. No schema, migration, or table. The registry is process-local and
rebuilt from scratch on each subscribe. This keeps the upstream merge (which
reworks `internal/notifications/*`) conflict-free: the broker lives in a new
package and does not edit `internal/notifications/service/service.go`.

## Security

- **Two identity paths, unchanged.** External subscribe authorizes against the
  PAT identity already on the request context; in-session subscribe authorizes
  against the task-owner identity derived by `scope.Resolver` from the stream's
  execution — never from the agent-supplied payload.
- **No existence leak.** A denial and a genuine miss both return the same
  `RESOURCE_NOT_FOUND` / `INVALID_PARAMS` error with a message that names the
  rule (`"task resource is not visible to this caller"`), mirroring the task
  service's `*NotFound` sentinel convention.
- **Registry is the boundary.** The registry is written only by the authorized
  subscribe path; delivery is gated on registry membership. Authorization is
  enforced at subscribe time; the in-session stream's identity is re-derived on
  every dispatch, so a disabled owner's stream is denied at its next dispatch.
- **agentctl cannot self-authorize** (no DB, no task service) — its subscribe
  path always round-trips to the backend, which is the only authority.

## Observability

- `mcp_resource_notify_total` (label: `surface` = `external` | `session`) — fan-outs.
- `mcp_resource_drop_total` (label: `reason` = `queue_full` | `subscriber_full` | `worker_timeout`) — notifications that did not reach a subscriber: the bounded broker queue refused the event, a subscribed session channel was full or closed, or the delivery call did not complete.
- `mcp_resource_subscribe_denied_total` (label: `rule` = `malformed_uri` | `not_visible`) — refusals.
- Structured zap logs mirror each counter; no task/session IDs in labels.

## Reference shapes

`internal/mcp/server` additions:

```go
type ResourceAuthorizer interface {
    AuthorizeSubscribe(ctx context.Context, uri string) error
}

func (s *Server) NotifyResource(uri string)

func WithResourceAuthorizer(a ResourceAuthorizer) ServerOption
```

`internal/mcp/handlers` addition:

```go
func (h *Handlers) handleAuthorizeResourceSubscribe(ctx context.Context, msg *ws.Message) (*ws.Message, error)
```

`internal/agent/runtime/agentctl` addition:

```go
func (c *Client) NotifyResource(ctx context.Context, uri string) error
```

`internal/agentctl/server/api` addition:

```go
func (s *Server) handleNotifyResource(c *gin.Context) // POST /api/v1/mcp/resource-notify
```

### Skeleton: the subscription interceptor (riskiest piece)

```go
// interceptResourceSubscriptions wraps the MCP transport handlers so that
// resources/subscribe, resources/unsubscribe and subscriptions/listen are
// validated and authorized before mcp-go sees them. mcp-go has no hook that can
// reject a subscribe (handleSubscribe returns EmptyResult unless the session
// implements SessionWithResourceSubscriptionsErr, which the built-in sessions do
// not), so the refusal must happen here.
func (s *Server) interceptResourceSubscriptions(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        // 1. Peek the JSON-RPC method without consuming the body:
        //    read all, json.Unmarshal into {Method string; ID any; Params json.RawMessage},
        //    then restore r.Body (io.NopCloser over the buffered bytes).
        // 2. If method not in {resources/subscribe, resources/unsubscribe,
        //    subscriptions/listen}: delegate unchanged.
        // 3. Validate uri form: must match tasks://<uuid>. Malformed -> refuse.
        // 4. s.authorizer.AuthorizeSubscribe(ctx, uri). Denied -> refuse.
        // 5. On subscribe/unsubscribe: update s.subscriptions (record/remove
        //    sessionID -> uri) keyed by the transport session ID
        //    (Mcp-Session-Id header / request context session).
        // 6. Refusal framing:
        //    - streamable HTTP (POST /mcp): write HTTP 200 + JSON-RPC error body
        //      {"jsonrpc":"2.0","id":<id>,"error":{"code":-32002,"message":"..."}}
        //      (INVALID_PARAMS on modern) and return without delegating.
        //    - SSE (POST /message): write HTTP 202 and push a JSON-RPC error
        //      frame to the session via the SSE per-session send used by
        //      SendNotificationToSpecificClient, then return.
        // 7. Otherwise delegate to next (mcp-go).
        next.ServeHTTP(w, r)
    })
}
```

Wire the interceptor in `RegisterRoutes` and `RegisterBackendRoutes` around the
`/mcp` (streamable HTTP) and `/message` (SSE) handlers, matching the transport
framing each expects.

## Guards

Touch:

- `apps/backend/internal/mcp/server/` — capability, resources, registry,
  interceptor, authorizer, `NotifyResource`.
- `apps/backend/internal/mcp/handlers/` — `mcp.resource.authorize_subscribe`.
- `apps/backend/internal/agentctl/server/api/server.go` — notify endpoint + route.
- `apps/backend/internal/agent/runtime/agentctl/client.go` — `NotifyResource`.
- new `apps/backend/internal/mcp/resourcebroker/` — the broker.
- `apps/backend/internal/backendapp/` — wiring only.

Do **not** touch:

- `internal/notifications/**` (upstream merge rewrites it).
- `internal/mcp/scope/**`, `internal/task/service/service_access.go` (authz rules).
- `internal/task/service/service_events.go` (event payloads).
- The agent-stream reader/writer (`internal/agentctl/server/api/agent.go`) — the
  delivery path is HTTP, not the agent stream.
- No new third-party dependency; no mcp-go fork/vendoring.

Prohibitions: no public renames, no change to existing tool names or error text,
no opportunistic refactors, no waking an agent from a notification.

## Alternatives rejected

- **Vendor/patch mcp-go** so built-in sessions implement
  `SessionWithResourceSubscriptionsErr` (clean refusal, no body parsing).
  Rejected: the fork pins upstream mcp-go with no `replace`; a maintained fork is
  a durable divergence and ongoing merge cost for one refusal path. The wrapper
  is fork-local and testable.
- **Centralized registry in the backend** (`executionID + MCP sessionID → uri`).
  Rejected: the MCP session object lives in the transport host; pushing its ID
  into the backend couples two processes for no gain. The backend already
  notifies per-execution via the `SetPluginTools` shape.
- **Accept-and-never-deliver for disallowed URIs.** Fails AC-5 outright.
- **Reuse the browser notification providers** (`internal/notifications`) for
  agent delivery. Rejected: they are human/browser-shaped and the brief forbids it.
- **Guarantee exactly-once by changing the producer event contract.** A
  state-changing move could always notify exactly once if `task.moved` were
  published behind its own `task.state_changed` in the per-task queue, or if the
  pair carried a move-state marker. Rejected: a reordered pair is observationally
  identical to a state-preserving move followed by a later state change, and the
  broker can always err safely toward a duplicate because the notification is
  URI-only and a `resources/read` after either one returns the same state.
  Ordering `task.moved` behind the queue would also delay the orchestrator's
  `on_exit`/`on_enter` move processing, and a marker changes a shared
  `internal/task/service` contract for a cosmetic gain. At-least-once is the
  deliberate contract (see Coalescing).

## Open decisions

- None blocking. One documented limitation: modern protocol (`2026-07-28`)
  clients cannot use `resources/subscribe` (removed upstream) and
  `subscriptions/listen` acknowledgement is emitted by mcp-go before the fork can
  refuse, so the named-rule refusal is enforced for legacy `2025-06-18` (the
  fork's default) and modern refusal is best-effort via delivery gating only.
