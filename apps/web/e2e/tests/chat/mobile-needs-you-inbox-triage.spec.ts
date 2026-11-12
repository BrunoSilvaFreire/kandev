// REQ-TASKS-MCPOPS-007.6: the same filter, bulk dismiss, and undo flow on a
// phone-sized, coarse-pointer viewport, where the toolbar collapses into a
// sheet.
import { test, expect } from "../../fixtures/test-base";
import { waitForSessionState } from "../../helpers/session";

test.describe("Needs-you Inbox triage (mobile)", () => {
  test("filters, bulk dismisses, and undoes from the sheet", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(120_000);

    const first = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Mobile Triage Alpha",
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
      "Mobile Triage Beta",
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
      .filter({ hasText: "Mobile Triage Alpha" });
    const betaRow = testPage
      .getByTestId("needs-you-inbox-row")
      .filter({ hasText: "Mobile Triage Beta" });
    await expect(alphaRow).toBeVisible({ timeout: 30_000 });
    await expect(betaRow).toBeVisible({ timeout: 30_000 });

    // The toolbar is behind a sheet on a phone viewport.
    await testPage.getByTestId("needs-you-triage-filters-open").click();
    const search = testPage.getByTestId("needs-you-triage-search");
    await expect(search).toBeVisible({ timeout: 10_000 });
    await search.fill("Mobile Triage Alpha");
    await testPage.keyboard.press("Escape");
    await expect(betaRow).toHaveCount(0);
    await expect(alphaRow).toHaveCount(1);

    // Clear the filter so the dismissed row's absence is the sidecar, not the search.
    await testPage.getByTestId("needs-you-triage-filters-open").click();
    await testPage.getByTestId("needs-you-triage-clear").click();
    await testPage.keyboard.press("Escape");
    await expect(betaRow).toHaveCount(1);

    await alphaRow.getByTestId("needs-you-inbox-row-select").click();
    await expect(testPage.getByTestId("needs-you-triage-bulk-bar")).toBeVisible();
    await testPage.getByTestId("needs-you-triage-bulk-dismiss").click();
    await expect(alphaRow).toHaveCount(0, { timeout: 20_000 });
    await expect(betaRow).toHaveCount(1);

    const undo = testPage.locator("[data-sonner-toast]").getByRole("button", { name: /undo/i });
    await expect(undo).toBeVisible({ timeout: 15_000 });
    await undo.click();
    await expect(alphaRow).toHaveCount(1, { timeout: 20_000 });
  });
});
