---
status: current
system: tasks
requirements:
  - REQ-TASKS-SESSION-HANDOFF-003
created: 2026-11-03
owners:
  - kandev
---

# Resume-with-handoff context reset timeout system design

## Purpose and boundaries

This design fixes the resume-with-handoff failure on ACP agents whose
`session/new` spawns a full CLI subprocess (observed with
`@agentclientprotocol/claude-agent-acp`, ~17.7s at boot). It changes only the
context-reset request bound, the recovery behavior when that reset is fenced,
and the way a reset failure is propagated and surfaced. It does not change
handoff extraction, eligibility, request validation, prompt composition, or the
move-entry handoff path.

The owning requirement is `REQ-TASKS-SESSION-HANDOFF-003` (resume with handoff),
whose "Failure and recovery" table already specifies that a reset failure is
"error returned". The defect is that the returned error was unclassified, so
both the backend route and the web hook collapsed it into a generic message.

## Root cause (verified)

1. `resetAgentContextRequestTimeout = 10 * time.Second`
   (`apps/backend/internal/agent/runtime/lifecycle/manager_interaction.go:30`)
   bounds `client.ResetSession` (line 1076). For ACP adapters whose
   `session/new` spawns the full Claude Code CLI
   (`adapter_session.go:705-732` → `acp-agent.js` `newSession`), this budget is
   exceeded (~17.7s), so `resetCtx.Err()` is `context.DeadlineExceeded`.

2. On that deadline, `manager_interaction.go:1086-1094` calls
   `execution.failContextReset(true, ...)`, which permanently sets
   `contextResetFenced` (`execution_context_reset.go:125-135`). The timeout
   branch does not fall back to `restartAgentProcess`, unlike the
   "session reset not supported" branch (lines 1095-1102) and the config/MCP
   resolution branches (lines 1053, 1066) which do.

3. Once fenced, admission returns `ErrContextResetFenced` immediately
   (`execution_context_reset.go:68-73`), so every subsequent resume attempt on
   that in-memory execution fails before reaching the provider.

4. The error is then masked three times:
   - `Service.resetAgentContext` (bool wrapper,
     `event_handlers_workflow.go:7634-7637`) discards the wrapped error from
     `resetAgentContextWithError` (line 7744: `provider context reset: %w`).
     `Service.ResetAgentContext` (`task_operations.go:11244-11267`) therefore
     returns only `failed to reset agent context for session <id>`.
   - `writeResumeHandoffError` (`message_handlers.go:426-444`) has no case for
     a reset failure, so it returns HTTP 500
     `{"error": "failed to resume with handoff"}` with no `error_code`.
   - `useResumeWithHandoff` (`use-resume-with-handoff.ts:89-100`) only
     special-cases `error_code === "extraction_failed"`; everything else maps
     to `task:resumeHandoffFailed` ("Could not resume with handoff.").

The MCP `resume_session_with_handoff_kandev` tool has a parallel mapper
`resumeHandoffErrorResponse` (`internal/mcp/handlers/task_health.go:285-308`)
that mirrors the HTTP mapper and must change in lockstep.

## Proposed changes

### 1. Raise and inject the reset request timeout

Replace the package constant with a `Manager` field so ACP subprocess spawn
fits the budget and tests can shorten it.

In `manager.go` (`Manager` struct, alongside `startupRecoveryDelay`):

```go
// resetAgentContextRequestTimeout returns the bound applied to the in-process
// session/new reset request. ACP adapters that spawn a full CLI subprocess
// (claude-agent-acp) need ~20s, so the default is 60s. Tests may override it
// with a short value.
resetAgentContextRequestTimeout func() time.Duration
```

In `manager_interaction.go`, replace the const block entry
(`resetAgentContextRequestTimeout = 10 * time.Second`) with a default and a
method:

```go
const resetAgentContextRequestTimeoutDefault = 60 * time.Second

func (m *Manager) resetRequestTimeout() time.Duration {
	if m.resetAgentContextRequestTimeout != nil {
		return m.resetAgentContextRequestTimeout()
	}
	return resetAgentContextRequestTimeoutDefault
}
```

Replace both usages — the provider request bound at line 1076 and the
post-reset reconcile bound at line 1132 — with `m.resetRequestTimeout()`.

`newTestManager` leaves the field nil (exercising the 60s default), and the two
timeout tests in `manager_interaction_reset_timeout_test.go` set a short
override (for example `func() time.Duration { return 100 * time.Millisecond }`)
so they keep their bounded assertions without waiting 60s.

### 2. Recover a fenced execution via process restart

In `Manager.ResetAgentContext`, treat the fenced admission error as a trigger
for the authoritative recovery instead of a hard failure:

```go
if err := execution.contextResetAdmissionError(); err != nil {
	if errors.Is(err, ErrContextResetFenced) {
		m.logger.Info("agent context reset fenced; recovering via process restart",
			zap.String("execution_id", executionID))
		return m.RestartAgentProcess(ctx, executionID)
	}
	return err
}
```

This is safe because `RestartAgentProcess` (`manager_interaction.go:1442-1464`)
kills the subprocess and starts a fresh one — authoritative regardless of
whether the timed-out `session/new` had provider-side effects — and its success
path calls `finishContextResetRecovery(true, "")`
(`execution_context_reset.go:143-150`) to clear the fence. The restart path
already handles a fenced execution during replacement
(`resetAgentRestartState`, `manager_interaction.go:1646-1653`).

### 3. Propagate the real reset error through the orchestrator

In `Service.ResetAgentContext` (`task_operations.go:11244`), use
`resetAgentContextWithError` (which retains the wrapped provider error) instead
of the bool wrapper:

```go
_, err := s.resetAgentContextWithError(ctx, session.TaskID, session, "user_request")
if err != nil {
	s.setSessionWaitingForInput(ctx, session.TaskID, sessionID)
	return fmt.Errorf("failed to reset agent context for session %s: %w", sessionID, err)
}
```

This keeps the STARTING→WAITING_FOR_INPUT state dance intact while preserving
the underlying error for logging and for the classifier below. The same method
is also the backend of the Reset Context toolbar button
(`internal/orchestrator/handlers/handlers.go:266`), which inherits the improved
error text.

### 4. Classify and surface a specific reset-failure code

Add an orchestrator sentinel beside the other handoff sentinels
(`resume_handoff.go`, next to `ErrExtractionFailed`):

```go
// ErrContextResetFailed classifies a resume-with-handoff reset failure. It is
// returned when ResetAgentContext fails after extraction succeeded.
ErrContextResetFailed = errors.New("failed to reset agent context")
```

In `ResumeWithHandoff` (`resume_handoff.go:166-168`), wrap the reset error:

```go
if err := s.ResetAgentContext(ctx, sessionID); err != nil {
	return ResumeHandoffResult{}, fmt.Errorf("%w: %v", ErrContextResetFailed, err)
}
```

In `writeResumeHandoffError` (`message_handlers.go:426-444`), add a case before
`default:`:

```go
case errors.Is(err, orchestrator.ErrContextResetFailed):
	c.JSON(http.StatusInternalServerError, gin.H{"error": "context_reset_failed", "error_code": "context_reset_failed"})
```

Add the same case to `resumeHandoffErrorResponse`
(`internal/mcp/handlers/task_health.go:285-308`):

```go
case errors.Is(err, orchestrator.ErrContextResetFailed):
	return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "context_reset_failed",
		map[string]interface{}{"error_code": "context_reset_failed"})
```

In `useResumeWithHandoff` (`use-resume-with-handoff.ts:94-99`), branch on the
new code:

```typescript
const errorCode = err instanceof ApiError ? err.errorCode : undefined;
if (errorCode === "extraction_failed") {
  setError(t("task:resumeHandoffCouldNotExtract"));
} else if (errorCode === "context_reset_failed") {
  setError(t("task:resumeHandoffContextResetFailed"));
} else {
  setError(t("task:resumeHandoffFailed"));
}
```

Add the locale key `resumeHandoffContextResetFailed` to
`apps/web/src/locales/en/task.json` and the six other catalogs
(`pt-pt`, `zh-cn`, `zh-hk`, `zh-tw`, `ja`, `ko`), with the Traditional Chinese
pair generated via `pnpm run i18n:zh-hant`. Suggested English value:

```json
"resumeHandoffContextResetFailed": "Could not reset the agent context. Try again, or restart the agent."
```

## Failure and recovery behavior

| Condition | Behavior after this change |
| --- | --- |
| `session/new` takes < 60s (normal ACP subprocess spawn) | In-process reset succeeds; resume proceeds. |
| `session/new` exceeds 60s (genuine hang) | Deadline fenced once; the next reset attempt recovers via process restart; resume proceeds. |
| Execution already fenced from a prior attempt | `ResetAgentContext` recovers via `RestartAgentProcess`; resume proceeds. |
| Provider reset returns a non-timeout error | `ErrContextResetFailed` → `context_reset_failed` (HTTP 500 + `error_code`; MCP internal error + `error_code`). |
| Extraction fails | `extraction_failed` (unchanged). |
| Session not eligible / quota exhausted / bad request | `not_eligible` / `provider_unavailable` / `invalid_request` (unchanged). |

## Reference shapes

The only new public identifiers are the `ErrContextResetFailed` sentinel (Go)
and the `resumeHandoffContextResetFailed` locale key (all catalogs). No API
field, DTO, persistence column, or wire message changes. `resetAgentContextRequestTimeout`
stops being a package constant and becomes a `Manager` field with a 60s default;
no caller outside `internal/agent/runtime/lifecycle` reads it.

## Guards

**Touch (and only touch):**

- `apps/backend/internal/agent/runtime/lifecycle/manager.go` — add the
  `resetAgentContextRequestTimeout func() time.Duration` field.
- `apps/backend/internal/agent/runtime/lifecycle/manager_interaction.go` —
  replace the const, add `resetRequestTimeout()`, use it at lines 1076/1132,
  add the fenced→restart fallback at the admission check.
- `apps/backend/internal/agent/runtime/lifecycle/manager_interaction_reset_timeout_test.go`
  and `manager_interaction_test.go` — add/adjust tests (see Testing).
- `apps/backend/internal/orchestrator/task_operations.go` — propagate the error
  in `Service.ResetAgentContext`.
- `apps/backend/internal/orchestrator/resume_handoff.go` — add the sentinel and
  wrap the reset error.
- `apps/backend/internal/task/handlers/message_handlers.go` — add the
  `ErrContextResetFailed` case in `writeResumeHandoffError`.
- `apps/backend/internal/mcp/handlers/task_health.go` — add the same case in
  `resumeHandoffErrorResponse`.
- `apps/web/hooks/domains/session/use-resume-with-handoff.ts` — branch on
  `context_reset_failed`.
- `apps/web/src/locales/*/task.json` — add `resumeHandoffContextResetFailed`.

**Do NOT touch:**

- `execution_context_reset.go` — the fence state machine, `failContextReset`,
  `finishContextResetRecovery`, and the admission ordering are correct as-is;
  the recovery is added at the `ResetAgentContext` caller, not inside the fence.
- `event_handlers_workflow.go` `resetAgentContextWithError` and the bool
  `resetAgentContext` wrapper — other workflow callers rely on the boolean
  contract; only the session-keyed `Service.ResetAgentContext` switches to the
  error-returning variant.
- `resume_handoff.go` extraction, eligibility, validation, and prompt
  composition logic.

**Prohibitions:** no new dependencies; no public renames; no changing existing
`error_code` strings or translated copy other than the added key; no
opportunistic refactors; no change to the existing "a cancelled reset request
must not enter restart fallback" guarantee for the *deadline-exceeded-during-
provider-request* case (the fallback added here is for the *already-fenced
admission* case only).

## Testing

- Backend `internal/agent/runtime/lifecycle`:
  - A new test asserts that a fenced execution (set by
    `exec.failContextReset(true, ...)`) recovers via `RestartAgentProcess` when
    `ResetAgentContext` is called — i.e. the fallback returns nil after a
    successful restart and clears the fence.
  - The two existing timeout tests keep their assertions but inject a short
    `resetAgentContextRequestTimeout` override.
  - A test asserts the default bound is 60s when the field is nil.
- Backend `internal/orchestrator`: a test asserts `ResumeWithHandoff` returns an
  error wrapping `ErrContextResetFailed` when the agent manager's
  `ResetAgentContext` returns a provider error.
- Backend `internal/task/handlers`: a test asserts `writeResumeHandoffError`
  maps `ErrContextResetFailed` to HTTP 500 with
  `{"error":"context_reset_failed","error_code":"context_reset_failed"}`.
- Backend `internal/mcp/handlers`: extend the existing
  `resumeHandoffErrorResponse` table test (`task_health_test.go`) with an
  `ErrContextResetFailed` case.
- Frontend: a unit test for `useResumeWithHandoff` asserts an `ApiError` with
  `errorCode === "context_reset_failed"` sets the
  `task:resumeHandoffContextResetFailed` message, not the generic one.
- i18n: `pnpm run i18n:check` and `pnpm run i18n:ratchet` pass; the new key is
  present in all seven catalogs.

Verification commands:

```bash
make -C apps/backend test                                  # or go test ./internal/agent/runtime/lifecycle/... ./internal/orchestrator/... ./internal/task/handlers/... ./internal/mcp/handlers/...
make -C apps/backend lint
cd apps && pnpm --filter @kandev/web lint && pnpm --filter @kandev/web typecheck
cd apps/web && pnpm run i18n:check
```

## Rejected alternatives

- **Raise the timeout to a fixed larger constant without injection.** Fixes the
  symptom but makes the internal-timeout unit tests slow or untestable. The
  `func() time.Duration` field mirrors `startupRecoveryDelay`.
- **Fall back to restart directly on deadline (change the timeout branch at
  lines 1086-1094).** The existing guarantee (an uncertain in-flight
  `session/new` is fenced, not restarted, because a late response could arrive)
  is deliberately preserved. Recovery happens on the next reset admission, after
  the in-flight request has settled.
- **A distinct `context_reset_fenced` code.** With the fenced→restart recovery,
  a fenced state never reaches the resume caller; `context_reset_failed` covers
  the residual restart-failure case. A second code would add an unreachable
  branch.
- **Surface the raw provider error text to the user.** Provider/utility strings
  can carry internal identifiers; the frontend already logs the raw error and
  shows stable translated copy, matching the existing `extraction_failed`
  pattern.

## Open decisions

- Whether 60s is sufficient for first-run Claude CLI downloads on cold machines.
  If not, the default (not the mechanism) is adjusted later; the injected field
  makes that a one-line change with no caller impact.
