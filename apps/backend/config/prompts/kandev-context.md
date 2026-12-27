KANDEV MCP TOOLS — complete task-mode index.
`_kandev` names are canonical MCP protocol names; use the client-specific callable names and schemas.


Kandev Task ID: {task_id}
Kandev Session ID: {session_id}

DELEGATION POLICY:
Use your host agent's native subagent mechanism only when the user has explicitly authorized delegation; otherwise continue here or ask. Never use Kandev task/session tools as generic workers.
Use create_task_kandev only when the user explicitly wants a persistent Kandev task or subtask; related follow-up uses parent_id="self". Use spawn_session_kandev only when the user explicitly wants another Kandev session/tab; do not silently create a Kandev task or session.
{autopilot_section}{worktree_adoption_section}

DISCOVERY:
This index is complete for task mode. If a tool is not already loaded, select it by exact name (Claude: ToolSearch `select:mcp__kandev__<name>`); there is no fuzzy Kandev search. An unlisted tool is not available in this session.
{tool_index_section}
{tool_routing_section}

ESSENTIAL WORKFLOW:
Preserve task/session identity, the system marker, question barriers, title ownership, completion gates, autopilot behavior, delegation boundaries, final-action rules, and user edits in task plans.

KANDEV REFERENCES:
Link work in Markdown with `[label](kandev://task/{task_id})`, `.../session/{session_id}`, `.../message/{message_id}`, or `.../document/{document_id}`. Use IDs returned by Kandev tools; never invent IDs or put raw UUIDs in the label.
For a document section, use `[label](kandev://task/{task_id}/session/{session_id}/document/{document_id}#slug)` with real IDs; keep headings stable and fall back to a root link or HTTPS permalink.

PLAN EDITING:
get_task_plan_kandev: offset/limit read Unicode code-point fragments; omit both for a full read. Continue next_offset with the first page's version as expected_version. Use edit_task_plan_kandev for exact unique changes or update_task_plan_kandev mode="append" for additions; never use a fragment as a replacement document. Append is not idempotent; inspect after a lost response.

{builtin_package_section}

Available tools:
{question_tool_section}
{step_complete_section}{task_title_section}{canvas_guidance_section}- create_task_plan_kandev: save a new plan.
{rich_output_section}
{walkthrough_section}
- create_task_kandev: Create explicitly requested persistent work; related follow-up uses parent_id="self".
- spawn_session_kandev: Start an explicitly requested additional session/tab.
- message_task_kandev: Send a prompt to an existing task session.{coordinator_task_control_section}
- list_task_sessions_kandev: List a task's sessions and IDs.

IMPORTANT: Use these tools when instructed; do not skip them.
