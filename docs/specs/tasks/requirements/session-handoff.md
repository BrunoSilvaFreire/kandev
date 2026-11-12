---
status: active
system: tasks
created: 2026-10-16
updated: 2026-10-17
owners:
  - kandev
---

# Session Handoff Requirements

## Overview

A handoff carries a concise, facts-only summary of earlier session work into a
fresh agent context. Kandev uses it to resume the same session after its
provider cache expires, to transfer work to another session or agent, and to
enter a workflow step manually. These requirements consolidate those paths into
one handoff request so that every surface offers the same choices, sends the
same summary shape, and spends tokens only on context the user chose.

## Terms

- **Handoff summary:** facts-only text extracted from a source session
  transcript (objective, decisions, work completed, current state, next steps).
- **Handoff request:** the user's choices for one handoff: optional
  instructions, attached sessions, and a discovery scope.
- **Attached context:** session transcripts the user explicitly selected.
- **Discovered context:** material Kandev gives the extraction agent because the
  user allowed a discovery scope, and which the agent chose to use.
- **Cache warning:** the estimated provider prompt cache for a session is near
  expiry or has expired. The estimate is a heuristic; providers expose no TTL.

## Requirements

### REQ-TASKS-SESSION-HANDOFF-001: Always-available resume control

**Intent:** Let users resume a session with a handoff at any time, from the
same place they reset agent context.

#### Acceptance criteria

- **AC-TASKS-SESSION-HANDOFF-001.1:** When a task chat has a session, the system
  shall show a Resume with Handoff control next to Reset Agent Context on
  desktop and mobile, including when the desktop toolbar is collapsed.
- **AC-TASKS-SESSION-HANDOFF-001.2:** When no cache warning is active, the control
  shall render in a compact icon form with an accessible label.
- **AC-TASKS-SESSION-HANDOFF-001.3:** When a cache warning is active, the control
  shall render as a highlighted labeled control reading "Resume with Handoff",
  without requiring a new message to arrive.
- **AC-TASKS-SESSION-HANDOFF-001.4:** When the session cannot be resumed (agent
  busy, no live execution, no agent message yet, or no utility agent
  configured), the control shall stay visible but disabled and state the
  reason.
- **AC-TASKS-SESSION-HANDOFF-001.5:** The system shall not show a second,
  separate resume offer above the composer.

### REQ-TASKS-SESSION-HANDOFF-002: Handoff request options

**Intent:** Let users guide every handoff with instructions and chosen context
while keeping the summary the core of the prompt.

#### Acceptance criteria

- **AC-TASKS-SESSION-HANDOFF-002.1:** When a user starts any handoff (resume,
  transfer, or manual move with handoff), the system shall offer an optional
  instructions field with Enhance Prompt with AI.
- **AC-TASKS-SESSION-HANDOFF-002.2:** When instructions are provided, the system
  shall send them after the handoff summary under an "Additional instructions"
  heading.
- **AC-TASKS-SESSION-HANDOFF-002.3:** The system shall let the user attach up to
  three other sessions of the same task as context.
- **AC-TASKS-SESSION-HANDOFF-002.4:** The system shall offer a discovery scope of
  None (default), This task, or Related tasks, and shall provide the extraction
  agent no material beyond the source transcript and attachments when the scope
  is None.
- **AC-TASKS-SESSION-HANDOFF-002.5:** The sent handoff shall present attached
  context and discovered context under separate labeled sections, and the
  panel shall list the attached sessions by name.
- **AC-TASKS-SESSION-HANDOFF-002.6:** The system shall bound the extraction input
  size and shall reject instructions larger than 32 KiB.

### REQ-TASKS-SESSION-HANDOFF-003: Resume with handoff

**Intent:** Continue the same session in a fresh context without re-reading the
full conversation.

#### Acceptance criteria

- **AC-TASKS-SESSION-HANDOFF-003.1:** When a user confirms Resume with Handoff,
  the system shall extract the handoff summary, reset the session's agent
  context, and send the composed handoff as the first prompt of the fresh
  context.
- **AC-TASKS-SESSION-HANDOFF-003.2:** When extraction fails, the system shall leave
  the agent context untouched and report the failure.
- **AC-TASKS-SESSION-HANDOFF-003.3:** When the reset succeeds but the prompt cannot
  be sent, the system shall return the composed prompt to the composer.
- **AC-TASKS-SESSION-HANDOFF-003.4:** The agent-facing resume tool shall accept the
  same handoff request options as the user surface.

### REQ-TASKS-SESSION-HANDOFF-004: Transfer to another session or agent

**Intent:** Give a new session or agent the same summary shape the resume path
uses, reviewable before sending.

#### Acceptance criteria

- **AC-TASKS-SESSION-HANDOFF-004.1:** When a user chooses a handoff summary as the
  context of a new session, the system shall draft it with the same extraction
  and handoff request options as resume, without resetting or prompting any
  session.
- **AC-TASKS-SESSION-HANDOFF-004.2:** The drafted text shall appear in the editable
  prompt before the session starts, with attached and discovered sections
  labeled.
- **AC-TASKS-SESSION-HANDOFF-004.3:** A draft shall work for a session whose agent
  is no longer running.

### REQ-TASKS-SESSION-HANDOFF-005: Manual move overrides

**Intent:** Let a manual step move, including Move Here, choose its recipient
session, whether the agent starts, and whether a handoff accompanies it.

#### Acceptance criteria

- **AC-TASKS-SESSION-HANDOFF-005.1:** When a user moves a task to another step,
  the move options shall let the user choose the recipient: the workflow
  default, a specific prior session of the task, or a new session.
- **AC-TASKS-SESSION-HANDOFF-005.2:** A chosen prior session shall take precedence
  over the step's primary-session designation and start policy for that entry
  only; the durable step configuration shall not change.
- **AC-TASKS-SESSION-HANDOFF-005.3:** When the user turns off Start agent
  automatically, the system shall enter the step without starting a turn and
  shall not run a handoff.
- **AC-TASKS-SESSION-HANDOFF-005.4:** When the user enables handoff on a move, the
  system shall extract the summary from the session active before the move and
  lead the recipient's entry prompt with it, regardless of the cache estimate.
- **AC-TASKS-SESSION-HANDOFF-005.5:** When a move handoff cannot be extracted or
  applied, the system shall pause the entry into the existing continuation
  recovery decision instead of sending the entry prompt.
- **AC-TASKS-SESSION-HANDOFF-005.6:** The move preview shall reflect the chosen
  recipient.
- **AC-TASKS-SESSION-HANDOFF-005.7:** The system shall reject a recipient session
  that does not belong to the task or is terminal.

## Exclusions

- Changing the automatic cold-cache handoff on step entry
  (`features.coldCacheAutoHandoff`) beyond sharing the extraction input.
- Tool-using extraction agents that browse sessions or tasks on demand;
  discovery supplies a bounded, server-selected corpus.
- Cross-workspace task handoff (`docs/specs/cross-workspace-task-handoff/`).
- Previewing the summary before a same-session resume is sent.
