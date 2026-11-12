import { expectPreviewFooter } from "./workflow-move-preview-assertions";
import { expect, test } from "../../fixtures/test-base";
import { dwell } from "../../helpers/causal-waits";
import {
  expectMoveInstructionsDelivered,
  fillMoveOverrides,
  MOVE_INSTRUCTIONS,
  seedMoveOverrideFixture,
  selectMoveRecipient,
  setMoveAutoStart,
  setMoveHandoff,
  TARGET_STEP_MESSAGE,
  waitForMoveRequest,
} from "./workflow-step-move-overrides-helpers";

type SpecApiClient = Parameters<typeof seedMoveOverrideFixture>[1];

/**
 * Count messages the session received as input (author_type "user") whose
 * content includes the given needle. Filtering to user-authored messages counts
 * what the backend actually delivered and excludes the mock agent's reply, which
 * echoes a plain-text prompt back and would otherwise double the count.
 */
async function countSessionMessages(
  apiClient: SpecApiClient,
  sessionId: string,
  needle: string,
): Promise<number> {
  const { messages } = await apiClient.listSessionMessages(sessionId);
  return messages.filter(
    (message) => message.author_type === "user" && message.content.includes(needle),
  ).length;
}

async function sessionState(
  apiClient: SpecApiClient,
  taskId: string,
  sessionId: string,
): Promise<string> {
  const { sessions } = await apiClient.listTaskSessions(taskId);
  return sessions.find((session) => session.id === sessionId)?.state ?? "";
}

/** Poll until the task has committed to the given workflow step. */
async function waitForStepCommitted(
  apiClient: SpecApiClient,
  taskId: string,
  stepId: string,
): Promise<void> {
  await expect
    .poll(async () => (await apiClient.getTask(taskId)).workflow_step_id, {
      timeout: 20_000,
      message: `waiting for task ${taskId} to commit to step ${stepId}`,
    })
    .toBe(stepId);
}

/**
 * Open the compact anchored move-options surface from the desktop stepper.
 * Fine-pointer hover reveals it; the one-shot fields are opt-in.
 */
async function openStepperMoveOptions(testPage: Parameters<typeof waitForMoveRequest>[0]) {
  await testPage.getByTestId("workflow-step-Verify").hover();
  await expect(testPage.getByTestId("workflow-step-popover")).toBeVisible();
  await testPage.getByTestId("workflow-step-move-options-trigger").click();
  await expect(testPage.getByTestId("handoff-instructions")).toBeVisible();
}

test("moves with Ctrl+Enter and one-shot options from the desktop stepper", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  const fixture = await seedMoveOverrideFixture(
    testPage,
    apiClient,
    seedData,
    "Desktop Move Override",
  );
  const defaultsBefore = (await apiClient.listWorkflowSteps(fixture.workflowId)).steps.find(
    (step) => step.id === fixture.targetStepId,
  );
  expect(defaultsBefore).toBeDefined();

  await openStepperMoveOptions(testPage);
  await fillMoveOverrides(testPage);
  const moveRequest = waitForMoveRequest(testPage, fixture.taskId);
  await testPage.getByTestId("handoff-instructions").press("Control+Enter");

  expect((await moveRequest).postDataJSON()).toEqual({
    workflow_id: expect.any(String),
    workflow_step_id: fixture.targetStepId,
    position: 0,
    entry_options: {
      reset_context: true,
      instructions: MOVE_INSTRUCTIONS,
    },
  });
  await expect(fixture.session.stepperStep("Verify")).toHaveAttribute("aria-current", "step", {
    timeout: 15_000,
  });
  await expectMoveInstructionsDelivered(fixture.session);

  // The move applies in place: the task keeps its single primary session.
  expect((await apiClient.getTask(fixture.taskId)).primary_session_id).toBe(
    fixture.primarySessionId,
  );
  await expect
    .poll(() => countSessionMessages(apiClient, fixture.primarySessionId, MOVE_INSTRUCTIONS), {
      timeout: 30_000,
      message: "instructions were not delivered exactly once to the primary session",
    })
    .toBe(1);

  // The overlay is one-shot: the target step's durable configuration is untouched.
  const defaultsAfter = (await apiClient.listWorkflowSteps(fixture.workflowId)).steps.find(
    (step) => step.id === fixture.targetStepId,
  );
  expect(defaultsAfter).toEqual(defaultsBefore);
});

test("uses the desktop next-step anchored form for the same one-shot move contract", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  const fixture = await seedMoveOverrideFixture(
    testPage,
    apiClient,
    seedData,
    "Desktop Sidecar Move Override",
  );
  const nextStepButton = testPage.getByTestId("proceed-next-step");
  await expect(nextStepButton).toBeVisible();
  await nextStepButton.hover();
  await expect(testPage.getByTestId("proceed-next-step-options")).toBeVisible();
  await expectPreviewFooter(
    testPage.getByTestId("proceed-next-step-options"),
    "workflow-move-submit",
  );
  await fillMoveOverrides(testPage);
  const moveRequest = waitForMoveRequest(testPage, fixture.taskId);
  await testPage.getByTestId("handoff-instructions").press("Control+Enter");

  expect((await moveRequest).postDataJSON()).toMatchObject({
    workflow_step_id: fixture.targetStepId,
    entry_options: {
      reset_context: true,
      instructions: MOVE_INSTRUCTIONS,
    },
  });
  await expect(fixture.session.stepperStep("Verify")).toHaveAttribute("aria-current", "step", {
    timeout: 15_000,
  });
  expect((await apiClient.getTask(fixture.taskId)).primary_session_id).toBe(
    fixture.primarySessionId,
  );
  await expect
    .poll(() => countSessionMessages(apiClient, fixture.primarySessionId, MOVE_INSTRUCTIONS), {
      timeout: 30_000,
      message: "instructions were not delivered exactly once to the primary session",
    })
    .toBe(1);
});

test("keeps the desktop next-step form open when clicking a checkbox label", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  await seedMoveOverrideFixture(testPage, apiClient, seedData, "Desktop Label Focus");

  const nextStepButton = testPage.getByTestId("proceed-next-step");
  await nextStepButton.hover();
  const form = testPage.getByTestId("proceed-next-step-options");
  await expect(form).toBeVisible();

  await form.hover();
  await form.getByText("Start agent automatically", { exact: true }).click();

  await expect(form).toBeVisible();
  await expect(form.getByTestId("workflow-move-auto-start")).not.toBeChecked();
});

test("skip step prompt with instructions delivers only the instructions", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  const fixture = await seedMoveOverrideFixture(
    testPage,
    apiClient,
    seedData,
    "Desktop Skip With Instructions",
  );

  await openStepperMoveOptions(testPage);
  await fillMoveOverrides(testPage, { resetContext: false, skipStepPrompt: true });
  const moveRequest = waitForMoveRequest(testPage, fixture.taskId);
  await testPage.getByTestId("workflow-step-move-here").click();

  expect((await moveRequest).postDataJSON()).toEqual({
    workflow_id: expect.any(String),
    workflow_step_id: fixture.targetStepId,
    position: 0,
    entry_options: {
      skip_step_prompt: true,
      instructions: MOVE_INSTRUCTIONS,
    },
  });
  await expect(fixture.session.stepperStep("Verify")).toHaveAttribute("aria-current", "step", {
    timeout: 15_000,
  });
  await expectMoveInstructionsDelivered(fixture.session);
  await expect
    .poll(() => countSessionMessages(apiClient, fixture.primarySessionId, MOVE_INSTRUCTIONS), {
      timeout: 30_000,
      message: "instructions were not delivered exactly once to the primary session",
    })
    .toBe(1);

  // The step's durable prompt (and its e2e:message) is suppressed for this entry.
  await dwell(testPage, 2_000, "negative-assertion", "target step prompt must stay suppressed");
  expect(await countSessionMessages(apiClient, fixture.primarySessionId, TARGET_STEP_MESSAGE)).toBe(
    0,
  );
});

test("skip step prompt without instructions starts no turn and parks for input", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  const fixture = await seedMoveOverrideFixture(
    testPage,
    apiClient,
    seedData,
    "Desktop Skip No Instructions",
  );

  await openStepperMoveOptions(testPage);
  await fillMoveOverrides(testPage, {
    resetContext: false,
    skipStepPrompt: true,
    instructions: "",
  });
  const moveRequest = waitForMoveRequest(testPage, fixture.taskId);
  await testPage.getByTestId("workflow-step-move-here").click();

  expect((await moveRequest).postDataJSON()).toEqual({
    workflow_id: expect.any(String),
    workflow_step_id: fixture.targetStepId,
    position: 0,
    entry_options: {
      skip_step_prompt: true,
    },
  });
  await waitForStepCommitted(apiClient, fixture.taskId, fixture.targetStepId);

  // No prompt and no instructions: no turn starts, the session parks for input,
  // and the target step's durable message never appears.
  await expect
    .poll(() => sessionState(apiClient, fixture.taskId, fixture.primarySessionId), {
      timeout: 30_000,
      message: "skip-with-no-instructions session did not settle",
    })
    .toBe("WAITING_FOR_INPUT");
  await dwell(testPage, 2_000, "negative-assertion", "no turn should start for a bare skip move");
  expect(await countSessionMessages(apiClient, fixture.primarySessionId, TARGET_STEP_MESSAGE)).toBe(
    0,
  );
  expect(await sessionState(apiClient, fixture.taskId, fixture.primarySessionId)).toBe(
    "WAITING_FOR_INPUT",
  );
});

test("moves to a chosen prior session via session_id", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  const fixture = await seedMoveOverrideFixture(
    testPage,
    apiClient,
    seedData,
    "Desktop Recipient Move",
  );
  await openStepperMoveOptions(testPage);
  await selectMoveRecipient(testPage, "Agent");
  const moveRequest = waitForMoveRequest(testPage, fixture.taskId);
  await testPage.getByTestId("handoff-instructions").press("Control+Enter");

  expect((await moveRequest).postDataJSON()).toMatchObject({
    workflow_step_id: fixture.targetStepId,
    entry_options: { session_id: fixture.primarySessionId },
  });
  await waitForStepCommitted(apiClient, fixture.taskId, fixture.targetStepId);
});

test("forces a fresh session via new_session", async ({ testPage, apiClient, seedData }) => {
  const fixture = await seedMoveOverrideFixture(
    testPage,
    apiClient,
    seedData,
    "Desktop New Session Move",
  );
  await openStepperMoveOptions(testPage);
  await selectMoveRecipient(testPage, "New session");
  const moveRequest = waitForMoveRequest(testPage, fixture.taskId);
  await testPage.getByTestId("handoff-instructions").press("Control+Enter");

  expect((await moveRequest).postDataJSON()).toMatchObject({
    workflow_step_id: fixture.targetStepId,
    entry_options: { new_session: true },
  });
  await waitForStepCommitted(apiClient, fixture.taskId, fixture.targetStepId);
});

test("enters without starting the agent when auto-start is off", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  const fixture = await seedMoveOverrideFixture(
    testPage,
    apiClient,
    seedData,
    "Desktop Auto Start Off",
  );
  await openStepperMoveOptions(testPage);
  await setMoveAutoStart(testPage, false);
  const moveRequest = waitForMoveRequest(testPage, fixture.taskId);
  // Auto-start off disables the instructions field, so Ctrl+Enter has no
  // focused field to bubble from; submit with the form's Move Here button.
  await testPage.getByTestId("workflow-step-move-here").click();

  expect((await moveRequest).postDataJSON()).toMatchObject({
    workflow_step_id: fixture.targetStepId,
    entry_options: { skip_step_prompt: true },
  });
});

test("moves with a handoff summary", async ({ testPage, apiClient, seedData }) => {
  const fixture = await seedMoveOverrideFixture(
    testPage,
    apiClient,
    seedData,
    "Desktop Handoff Move",
  );
  await openStepperMoveOptions(testPage);
  await setMoveHandoff(testPage, true);
  const moveRequest = waitForMoveRequest(testPage, fixture.taskId);
  await testPage.getByTestId("handoff-instructions").press("Control+Enter");

  const body = (await moveRequest).postDataJSON() as {
    entry_options?: { handoff?: { attached_session_ids?: string[]; discovery?: string } };
  };
  expect(body.entry_options?.handoff).toEqual({
    attached_session_ids: [],
    discovery: "none",
  });
  await waitForStepCommitted(apiClient, fixture.taskId, fixture.targetStepId);
});
