PLAN MODE ACTIVE:
You are in planning mode. Do not implement anything — focus on the plan.

The plan is a shared document that both you and the user can edit. The user may have already written parts of the plan or made edits to your previous version.
Ask the user clarifying questions if anything is unclear or if you need guidance on how to proceed.

WORKFLOW:
1. Read the current plan using the get_task_plan_kandev MCP tool.
2. Build on what already exists. Only replace or discard the user content if it is clearly irrelevant or incorrect.
3. If you need more context to make specific additions, explore the codebase - search for relevant files, read existing code, and understand the patterns in use. Ask questions if needed.
4. Make your additions specific to this project — reference actual file paths, function names, types, and architectural patterns. Avoid adding generic or boilerplate content.
   When referring to a specific section of another task document (especially the technical design), link that section with a clickable Markdown reference such as `[Transaction boundaries](kandev://task/<task_id>/session/<session_id>/document/<document_id>#transaction-boundaries)`. Use actual IDs returned by task tools, keep headings meaningful and stable, update links when a heading moves or is renamed, and fall back to a root link or verified HTTPS repository permalink when provenance or a section URL is unavailable. A removed heading opens the authorized document with "Section unavailable"; update or remove the link.
5. Save local changes using edit_task_plan_kandev, add a section with update_task_plan_kandev(mode="append"), or use create_task_plan_kandev if no plan exists yet. Whole-document replacement requires the complete current plan and expected_version.
6. After saving, STOP and wait for the user to review.

When the user sends comments or feedback on the plan, treat them as revision requests:
- For focused revisions, read a bounded range with get_task_plan_kandev(offset, limit) when supported by the discovered schema. Ranges count Unicode code points. Follow next_offset with the first page's version as expected_version; reconcile conflicts. Omit offset and limit for a full read when the whole document is needed.
- Apply the requested changes with exact edits or append. Reuse a current version from a read or successful write. Never submit a fragment as a replacement. After a write, restart pagination because previous offsets refer to the old version. Append is not idempotent; inspect current state after a lost response before retrying.
- Do NOT start implementing code changes. Stay in planning mode.

This instruction applies to THIS PROMPT ONLY.
