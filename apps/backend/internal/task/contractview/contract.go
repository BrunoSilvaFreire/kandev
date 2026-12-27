// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: turn a contract into the text agents read, and put it first in a
// prompt.
// Connections: used by the executor (session handover), the orchestrator (step
// entry and resume) and DocumentService (the task-contract document).
// Caveats: the contract is added to a prompt only when one is stored or the
// prompt points at it, so other tasks keep their prompts unchanged.

// Package contractview renders the task contract.
package contractview

import (
	"context"
	"fmt"
	"strings"

	"github.com/kandev/kandev/internal/agent/planinjection"
	"github.com/kandev/kandev/internal/task/models"
)

// PromptReference is the phrase a step prompt uses to point at the contract.
const PromptReference = "follow the task contract"

const maxListedFindings = 10

const separator = "\n\n---\n\n"

// ViewReader loads a contract with its live plan state.
type ViewReader interface {
	GetTaskContractView(ctx context.Context, taskID string) (*models.TaskContractView, error)
}

// Render formats the contract as markdown. Text that came from messages cannot
// open or close a system block.
func Render(view *models.TaskContractView) string {
	if view == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Task contract (revision %d)\n\n", view.Revision)
	b.WriteString("Order of precedence: newest user message, this contract, approved plan, step prompt, current handoff, summaries. ")
	b.WriteString("The user's standing global rules apply unless a quoted message overrides them.\n\n")

	fmt.Fprintf(&b, "## Objective\n\n%s", view.Objective)
	if view.ObjectiveMessageID != "" {
		fmt.Fprintf(&b, "\n\n(first user message: %s)", view.ObjectiveMessageID)
	}
	b.WriteString("\n\n## Constraints\n\n")
	renderConstraints(&b, view.Constraints)
	b.WriteString("\n## Authorizations\n\n")
	renderAuthorizations(&b, view.Authorizations)
	b.WriteString("\n## State now\n\n")
	renderLive(&b, view.Live)
	if view.ResumePoint != "" {
		fmt.Fprintf(&b, "\n## Resume point\n\n%s\n", view.ResumePoint)
		if view.ResumePointSessionID != "" {
			fmt.Fprintf(&b, "\n(set by session %s)\n", view.ResumePointSessionID)
		}
	}
	return strings.TrimSpace(planinjection.ContainTags(b.String()))
}

func renderConstraints(b *strings.Builder, constraints []models.TaskContractConstraint) {
	written := false
	for _, constraint := range constraints {
		if constraint.RetiredAt != nil {
			continue
		}
		written = true
		fmt.Fprintf(b, "- \"%s\" (%s)\n", strings.Join(strings.Fields(constraint.Text), " "), constraintSource(constraint))
	}
	if !written {
		b.WriteString("None recorded.\n")
	}
}

func constraintSource(c models.TaskContractConstraint) string {
	switch c.OriginState {
	case models.ConstraintOriginVerified:
		return "user message " + c.MessageID
	case models.ConstraintOriginConfirmed:
		return "confirmed by the user"
	}
	source := "not confirmed by the user"
	if c.ClaimedSource != "" {
		source += "; claimed source " + c.ClaimedSource
	}
	return source
}

func renderAuthorizations(b *strings.Builder, rows []models.TaskContractAuthorization) {
	byKind := make(map[string]models.TaskContractAuthorization, len(rows))
	for _, row := range rows {
		byKind[row.Kind] = row
	}
	for _, kind := range models.ContractAuthorizationKinds {
		label := strings.ReplaceAll(kind, "_", " ")
		row, ok := byKind[kind]
		if !ok {
			fmt.Fprintf(b, "- %s: not authorized\n", label)
			continue
		}
		fmt.Fprintf(b, "- %s: %s", label, row.Decision)
		if row.Scope != "" {
			fmt.Fprintf(b, ", %s", strings.Join(strings.Fields(row.Scope), " "))
		}
		fmt.Fprintf(b, " (user message %s)\n", row.SourceID)
	}
}

func renderLive(b *strings.Builder, live models.TaskContractLive) {
	if live.PlanRevision == 0 {
		b.WriteString("- Plan: none\n")
	} else {
		fmt.Fprintf(b, "- Plan: revision %d (sha256 %.12s)\n", live.PlanRevision, live.PlanHash)
	}
	if live.IncrementsTotal > 0 {
		fmt.Fprintf(b, "- Increments verified: %d of %d", live.IncrementsDone, live.IncrementsTotal)
		if live.NextIncrement != "" {
			fmt.Fprintf(b, "; next: %s", live.NextIncrement)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(b, "- Open review findings: %d\n", len(live.OpenFindings))
	for i, finding := range live.OpenFindings {
		if i == maxListedFindings {
			fmt.Fprintf(b, "  - and %d more\n", len(live.OpenFindings)-maxListedFindings)
			break
		}
		fmt.Fprintf(b, "  - %s: %s (%s)\n", finding.Severity, finding.Title, finding.ID)
	}
	if live.CurrentHandoff != nil {
		fmt.Fprintf(b, "- Current handoff: %s", live.CurrentHandoff.Key)
		if live.CurrentHandoff.StaleFor(live.PlanRevision) {
			fmt.Fprintf(b, " (stale: written for plan revision %d)", live.CurrentHandoff.EffectivePlanRevision())
		}
		b.WriteString("\n")
	}
}

// Lift returns the contract a prompt needs, and the prompt without the copy it
// may already start with. The contract is "" when the store has none, or when
// none is stored for the task and the prompt does not refer to one.
func Lift(ctx context.Context, store any, taskID, prompt string) (string, string, error) {
	reader, ok := store.(ViewReader)
	if !ok || taskID == "" {
		return "", prompt, nil
	}
	view, err := reader.GetTaskContractView(ctx, taskID)
	if err != nil {
		return "", prompt, fmt.Errorf("load task contract: %w", err)
	}
	if view == nil || (view.Revision == 0 && !strings.Contains(strings.ToLower(prompt), PromptReference)) {
		return "", prompt, nil
	}
	rendered := Render(view)
	return rendered, strings.Replace(prompt, rendered+separator, "", 1), nil
}

// First puts the contract before a prompt, once.
func First(ctx context.Context, store any, taskID, prompt string) (string, error) {
	rendered, rest, err := Lift(ctx, store, taskID, prompt)
	return Prepend(rendered, rest), err
}

// Prepend puts a rendered contract before a prompt that has something to say.
func Prepend(rendered, prompt string) string {
	if rendered == "" || strings.TrimSpace(prompt) == "" {
		return prompt
	}
	return rendered + separator + prompt
}
