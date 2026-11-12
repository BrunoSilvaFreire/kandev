// REQ-TASKS-MCPOPS-007.1/.4: the Needs-you tab filters, bulk dismisses, and
// undoes in one flow over two real clarification bundles. The filter is
// client-side; dismiss and undo go through the per-row sidecar endpoints.
import { test, expect } from "../../fixtures/test-base";
import { waitForSessionState } from "../../helpers/session";

test.describe("Needs-you Inbox triage", () => {
  test("filters, bulk dismisses, and undoes", async ({ testPage, apiClient, seedData }) => {
    test.setTimeout(120_000);

    const first = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Triage Alpha",
      seedData.agentProfileId,
      {
        description: "/e2e:clarification",
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    const second = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Triage Beta",
      seedData.agentProfileId,
      {
        description: "/e2e:clarification",
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    for (const task of [first, second]) {
      if (!task.session_id) throw new Error("expected an active clarification session");
      await waitForSessionState(apiClient, {
        taskId: task.id,
        sessionId: task.session_id,
        expectedState: "WAITING_FOR_INPUT",
        message: "clarification session should reach its blocking state before the Inbox opens",
        timeout: 60_000,
      });
    }

    await testPage.goto("/needs-you-inbox");
    const alphaRow = testPage
      .getByTestId("needs-you-inbox-row")
      .filter({ hasText: "Triage Alpha" });
    const betaRow = testPage.getByTestId("needs-you-inbox-row").filter({ hasText: "Triage Beta" });
    await expect(alphaRow).toBeVisible({ timeout: 30_000 });
    await expect(betaRow).toBeVisible({ timeout: 30_000 });

    // Filter: searching Alpha narrows the list to Alpha only.
    await testPage.getByTestId("needs-you-triage-search").fill("Triage Alpha");
    await expect(betaRow).toHaveCount(0);
    await expect(alphaRow).toHaveCount(1);

    // Clear: both rows return.
    await testPage.getByTestId("needs-you-triage-clear").click();
    await expect(betaRow).toHaveCount(1);

    // Select Alpha and bulk dismiss it.
    await alphaRow.getByTestId("needs-you-inbox-row-select").click();
    await expect(testPage.getByTestId("needs-you-triage-bulk-bar")).toBeVisible();
    await testPage.getByTestId("needs-you-triage-bulk-dismiss").click();

    // The convergence re-read removes the dismissed bundle.
    await expect(alphaRow).toHaveCount(0, { timeout: 20_000 });
    await expect(betaRow).toHaveCount(1);

    // Undo restores the dismissed row.
    const undo = testPage.locator("[data-sonner-toast]").getByRole("button", { name: /undo/i });
    await expect(undo).toBeVisible({ timeout: 15_000 });
    await undo.click();
    await expect(alphaRow).toHaveCount(1, { timeout: 20_000 });
  });
});
