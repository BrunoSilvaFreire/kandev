import { expect, test } from "../../fixtures/test-base";
import { SessionPage } from "../../pages/session-page";

test("human Remove submits a reasoned replacement-intent request", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  const task = await apiClient.createTask(seedData.workspaceId, "Completion gate Remove action", {
    workflow_id: seedData.workflowId,
    workflow_step_id: seedData.startStepId,
  });
  const seedResponse = await apiClient.rawRequest(
    "PUT",
    `/api/v1/tasks/${task.id}/completion-gate/criteria`,
    {
      expected_revision: 0,
      criteria: [
        {
          id: "required-review",
          description: "Review the task before completion",
          evidence_subject: { kind: "task_revision", id: task.id },
        },
      ],
    },
  );
  expect(seedResponse.ok).toBe(true);

  try {
    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();
    await session.addPanelButton().click();
    await testPage.getByTestId("add-panel-completion-requirements-item").click();
    const panel = testPage.getByTestId("task-completion-gate-panel");
    await expect(panel).toBeVisible();
    await expect(panel).toContainText("required-review: Review the task before completion");

    const requestPromise = testPage.waitForRequest(
      (request) =>
        new URL(request.url()).pathname === `/api/v1/tasks/${task.id}/completion-gate/criteria` &&
        request.method() === "PUT",
    );
    const responsePromise = testPage.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === `/api/v1/tasks/${task.id}/completion-gate/criteria` &&
        response.request().method() === "PUT",
    );
    await panel.getByRole("button", { name: "Remove" }).click();
    const dialog = testPage.getByRole("dialog");
    await expect(dialog).toBeVisible();
    const confirm = dialog.getByRole("button", { name: "Confirm" });
    await expect(confirm).toBeDisabled();
    await dialog.getByLabel("Reason").fill("The approved plan no longer requires this check.");
    await expect(confirm).toBeEnabled();
    await confirm.click();

    const request = await requestPromise;
    const body = request.postDataJSON() as {
      replacement_intent?: boolean;
      expected_revision?: number;
      human_confirmation?: { expected_revision?: number; reason?: string };
      criteria?: unknown[];
    };
    expect(body.replacement_intent).toBe(true);
    expect(body.expected_revision).toBe(1);
    expect(body.human_confirmation?.expected_revision).toBe(1);
    expect(body.human_confirmation?.reason).toBe(
      "The approved plan no longer requires this check.",
    );
    expect(body.criteria).toEqual([]);
    const response = await responsePromise;
    expect(response.ok()).toBe(true);
    await expect(panel.getByText("No completion criteria enrolled.")).toBeVisible();
  } finally {
    await apiClient.deleteTask(task.id).catch(() => undefined);
  }
});
