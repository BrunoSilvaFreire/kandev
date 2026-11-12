import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, fireEvent } from "@testing-library/react";
import { useState } from "react";
import { ApprovalRequestCard } from "./approval-request-card";
import type { ApprovalDecision } from "@/lib/approval";

afterEach(() => {
  cleanup();
});

const approval = { subject: "task_plan" as const, title: "Plan revision 2" };

function renderCard(overrides: Partial<Parameters<typeof ApprovalRequestCard>[0]> = {}) {
  const onDecision = vi.fn<(decision: ApprovalDecision) => void>();
  function Wrapper() {
    const [feedback, setFeedback] = useState("");
    return (
      <ApprovalRequestCard
        approval={approval}
        summary="What changed since the last request."
        feedback={feedback}
        onFeedbackChange={setFeedback}
        commentCount={0}
        subjectEdited={false}
        isSubmitting={false}
        onOpenPlan={vi.fn()}
        onDecision={onDecision}
        {...overrides}
      />
    );
  }
  render(<Wrapper />);
  return { onDecision };
}

describe("ApprovalRequestCard", () => {
  it("renders the title, summary, badge and actions", () => {
    renderCard();
    expect(screen.getByTestId("approval-request-card")).toBeTruthy();
    expect(screen.getByText("Plan revision 2")).toBeTruthy();
    expect(screen.getByText("What changed since the last request.")).toBeTruthy();
    expect(screen.getByText("Approve")).toBeTruthy();
    expect(screen.getByText("Revise")).toBeTruthy();
    expect(screen.getByText("Reject")).toBeTruthy();
  });

  it("keeps Revise disabled until feedback is entered", () => {
    renderCard();
    const revise = screen.getByText("Revise").closest("button") as HTMLButtonElement;
    expect(revise.disabled).toBe(true);

    const textarea = screen.getByLabelText("Feedback (optional)");
    fireEvent.change(textarea, { target: { value: "please tighten the scope" } });

    expect(revise.disabled).toBe(false);
  });

  it("enables Revise when plan comments are pending", () => {
    renderCard({ commentCount: 2 });
    const revise = screen.getByText("Revise").closest("button") as HTMLButtonElement;
    expect(revise.disabled).toBe(false);
    expect(screen.getByTestId("approval-comment-count")).toBeTruthy();
  });

  it("shows the edited indicator and enables Revise on an edit", () => {
    renderCard({ subjectEdited: true });
    expect(screen.getByTestId("approval-edited")).toBeTruthy();
    const revise = screen.getByText("Revise").closest("button") as HTMLButtonElement;
    expect(revise.disabled).toBe(false);
  });

  it("reports the chosen decision", () => {
    const { onDecision } = renderCard({ subjectEdited: true });
    fireEvent.click(screen.getByText("Approve"));
    fireEvent.click(screen.getByText("Reject"));
    fireEvent.click(screen.getByText("Revise"));
    expect(onDecision).toHaveBeenNthCalledWith(1, "approve");
    expect(onDecision).toHaveBeenNthCalledWith(2, "reject");
    expect(onDecision).toHaveBeenNthCalledWith(3, "revise");
  });
});

describe("ApprovalRequestCard criteria change", () => {
  it("shows a full-removal proposal and requires a reason to approve or reject", () => {
    renderCard({
      approval: {
        subject: "task_completion_criteria_change",
        title: "Replace completion criteria",
        criteria_change: {
          expected_revision: 3,
          plan_revision_id: "plan-r3",
          plan_write_version: "write-r3",
          old_criteria: [
            {
              id: "I3",
              description: "Old work",
              evidence_subject: { kind: "plan_increment", id: "I3" },
            },
          ],
          proposed_criteria: [],
          full_removal: true,
          rationale: "The approved plan removes this increment.",
        },
      },
    });
    expect(screen.getByRole("alert").textContent).toContain("removes every completion criterion");
    const approve = screen.getByText("Approve").closest("button") as HTMLButtonElement;
    const reject = screen.getByText("Reject").closest("button") as HTMLButtonElement;
    expect(approve.disabled).toBe(true);
    expect(reject.disabled).toBe(true);
    fireEvent.change(screen.getByLabelText("Enter a reason for this decision."), {
      target: { value: "Approved plan is authoritative." },
    });
    expect(approve.disabled).toBe(false);
    expect(reject.disabled).toBe(false);
  });
});

describe("ApprovalRequestCard criteria diff", () => {
  it("announces and distinguishes unchanged, modified, removed, and added criteria", () => {
    renderCard({
      approval: {
        subject: "task_completion_criteria_change",
        title: "Replace completion criteria",
        criteria_change: {
          expected_revision: 3,
          plan_revision_id: "plan-r3",
          plan_write_version: "write-r3",
          old_criteria: [
            {
              id: "I1",
              description: "Keep I1",
              evidence_subject: { kind: "plan_increment", id: "I1" },
            },
            {
              id: "I2",
              description: "Old I2",
              evidence_subject: { kind: "plan_increment", id: "I2" },
            },
            {
              id: "I3",
              description: "Remove I3",
              evidence_subject: { kind: "plan_increment", id: "I3" },
            },
          ],
          proposed_criteria: [
            {
              id: "I1",
              description: "Keep I1",
              evidence_subject: { kind: "plan_increment", id: "I1" },
            },
            {
              id: "I2",
              description: "Old I2",
              evidence_subject: { kind: "plan_increment", id: "I2-revised" },
            },
            {
              id: "I4",
              description: "Add I4",
              evidence_subject: { kind: "plan_increment", id: "I4" },
            },
          ],
          rationale: "The approved plan changes the remaining scope.",
        },
      },
    });
    expect(
      screen.getByRole("region", { name: "Proposed completion criteria change (gate revision 3)" }),
    ).toBeTruthy();
    expect(screen.getByText("I1: Unchanged")).toBeTruthy();
    expect(screen.getByText("I2: Modified")).toBeTruthy();
    expect(screen.getByText("I3: Removed")).toBeTruthy();
    expect(screen.getByText("I4: Added")).toBeTruthy();
    expect(screen.getByText("Existing evidence will be kept.")).toBeTruthy();
    expect(
      screen.getByText("Existing evidence will be cleared. This criterion must be verified again."),
    ).toBeTruthy();
    expect(screen.getByText("Evidence will be removed with this criterion.")).toBeTruthy();
    expect(
      screen.getByText("No evidence exists yet. The new criterion must be verified."),
    ).toBeTruthy();
    expect(screen.getByText("Current evidence subject: plan_increment: I2")).toBeTruthy();
    expect(screen.getByText("Proposed evidence subject: plan_increment: I2-revised")).toBeTruthy();
    expect(screen.getByText("The approved plan changes the remaining scope.")).toBeTruthy();
    expect(screen.getByLabelText("Enter a reason for this decision.")).toBeTruthy();
  });
});
