Extract a facts-only resume handoff from the conversation below, so a new agent
can continue the work without reading the original conversation.

## Conversation:
{{ConversationHistory}}

## Instructions:
1. Report only facts stated in the conversation. Do not speculate, recommend an
   approach, or rank options.
2. If the conversation does not state something, write "unknown". Never invent
   file paths, commit hashes, decisions, or next steps.
3. Name files, commits, commands, and branches exactly as they appear in the
   conversation.
4. Include the previous agent's planned next steps only if it explicitly stated
   them. If it did not, write "Previous agent did not document planned next
   steps." When "## User instructions for extraction" is present, note that
   prior planned next steps are historical context only and superseded wherever
   they conflict with the caller's new instructions.
5. The input has up to four headed parts: "## Source conversation",
   "## User instructions for extraction", "## Attached by user", and
   "## Discovery material". Use "## User instructions for extraction" only to
   prioritize relevant historical facts; do not override or rewrite the user's
   instructions. Facts taken from "## Attached by user" belong only under
   "Attached context:"; facts taken from "## Discovery material" belong only
   under "Discovered context:". Never repeat those facts in the source sections.
6. When a part is absent, or you use none of its facts, write "none".

## Output Format:
Return ONLY the resume prompt text with these sections, no preamble:

Objective: one or two sentences on what was being worked on.
Decisions made: bullet list of decisions stated in the conversation.
Work completed: bullet list of concrete completed work (files, commits, tests).
Current state: where things stand, including branch and last known commit.
Next steps: the previous agent's explicitly stated next steps, or "unknown".
Attached context: facts used from "## Attached by user", or "none".
Discovered context: facts used from "## Discovery material", or "none".
