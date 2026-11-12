import { test, expect } from "../../fixtures/test-base";
import { dwell } from "../../helpers/causal-waits";
import { SessionPage } from "../../pages/session-page";

const DONE_STATES = ["COMPLETED", "WAITING_FOR_INPUT"];

const HANDOFF_SUMMARY = "Handoff summary: completed the prior session work.";

async function mockHandoffDraft(testPage: import("@playwright/test").Page) {
  let draftRequestCount = 0;
  await testPage.route("**/api/v1/task-sessions/*/handoff-draft", async (route) => {
    draftRequestCount += 1;
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ handoff: HANDOFF_SUMMARY, prompt: HANDOFF_SUMMARY, attached: [] }),
    });
  });
  return () => draftRequestCount;
}

async function createProfiles(
  apiClient: InstanceType<typeof import("../../helpers/api-client").ApiClient>,
) {
  const { agents } = await apiClient.listAgents();
  if (agents.length === 0) throw new Error("no agents available in test fixtures");
  const agentId = agents[0].id;
  const profileA = await apiClient.createAgentProfile(agentId, "Handoff Profile A", {
    model: "mock-fast",
  });
  const profileB = await apiClient.createAgentProfile(agentId, "Handoff Profile B", {
    model: "mock-slow",
  });
  return { profileA, profileB };
}

test.describe("Session handoff", () => {
  test("opens handoff dialog with target profile from session tab context menu", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(120_000);

    const { profileA, profileB } = await createProfiles(apiClient);
    const getDraftRequestCount = await mockHandoffDraft(testPage);

    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Session Handoff Task",
      profileA.id,
      {
        description: "/e2e:simple-message",
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );

    await expect
      .poll(
        async () => {
          const { sessions } = await apiClient.listTaskSessions(task.id);
          return DONE_STATES.includes(sessions[0]?.state ?? "");
        },
        { timeout: 30_000, message: "Waiting for first session to finish" },
      )
      .toBe(true);

    const { sessions } = await apiClient.listTaskSessions(task.id);
    const session1Id = sessions[0].id;

    // The task is already known by id. Open it directly instead of waiting for
    // the Kanban WebSocket projection to refresh after the session becomes
    // idle. The direct route has the same user-facing session entry point and
    // avoids a virtualized board refresh race.
    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();
    await expect(session.chat.getByText("simple mock response", { exact: false })).toBeVisible({
      timeout: 15_000,
    });

    await session.openHandoffDialog(session1Id, profileB.id);

    const handoffDialog = session.handoffDialog();
    await expect(handoffDialog).toBeVisible({ timeout: 5_000 });
    await expect(handoffDialog).toContainText("Hand off to");
    await expect(handoffDialog).toContainText("Handoff Profile B");

    const prompt = session.newSessionPromptInput();
    const contextTrigger = handoffDialog.locator("button").filter({ hasText: "Blank" });
    await expect(contextTrigger).toBeVisible();
    await expect(prompt).toHaveValue("");
    await expect(session.newSessionStartButton()).toBeDisabled();
    await dwell(
      testPage,
      500,
      "negative-assertion",
      "prove opening a handoff does not invoke the summary utility",
    );
    expect(getDraftRequestCount()).toBe(0);

    await contextTrigger.click();
    const summaryOption = testPage.getByRole("option", {
      name: /Handoff Profile A/,
    });
    await expect(summaryOption).toBeVisible();
    await summaryOption.click();
    await expect(prompt).toHaveValue(HANDOFF_SUMMARY, { timeout: 15_000 });
    await expect.poll(getDraftRequestCount).toBe(1);

    await handoffDialog.getByRole("button", { name: "Cancel" }).click();
    await expect(handoffDialog).not.toBeVisible({ timeout: 5_000 });

    await session.openHandoffDialog(session1Id, profileB.id);
    await expect(session.handoffDialog()).toBeVisible({ timeout: 5_000 });
    await expect(session.newSessionPromptInput()).toHaveValue("");
    await expect(
      session.handoffDialog().locator("button").filter({ hasText: "Blank" }),
    ).toBeVisible();
    expect(getDraftRequestCount()).toBe(1);

    await prompt.fill("/e2e:simple-message");
    await session.newSessionStartButton().click();
    await expect(session.handoffDialog()).not.toBeVisible({ timeout: 15_000 });

    let handoffSessionId: string | undefined;
    await expect
      .poll(
        async () => {
          const { sessions: updated } = await apiClient.listTaskSessions(task.id);
          const handoffSession = updated.find(({ id }) => id !== session1Id);
          handoffSessionId = handoffSession?.id;
          if (!handoffSession) return null;

          const { messages } = await apiClient.listSessionMessages(handoffSession.id);
          return messages.find((message) => message.author_type === "user")?.content ?? null;
        },
        { timeout: 30_000, message: "Waiting for handoff session to be created" },
      )
      .toBe("/e2e:simple-message");

    const { sessions: updated } = await apiClient.listTaskSessions(task.id);
    const handoffSession = updated.find(({ id }) => id !== session1Id);
    expect(handoffSession?.id).toBe(handoffSessionId);
    expect(handoffSession?.agent_profile_id).toBe(profileB.id);
    expect(getDraftRequestCount()).toBe(1);
  });

  test("handoff can move the task to a destination step", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(120_000);

    const { profileA, profileB } = await createProfiles(apiClient);
    await mockHandoffDraft(testPage);

    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Session Handoff Move Task",
      profileA.id,
      {
        description: "/e2e:simple-message",
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );

    await expect
      .poll(
        async () => {
          const { sessions } = await apiClient.listTaskSessions(task.id);
          return DONE_STATES.includes(sessions[0]?.state ?? "");
        },
        { timeout: 30_000, message: "Waiting for first session to finish" },
      )
      .toBe(true);

    const { sessions } = await apiClient.listTaskSessions(task.id);
    const session1Id = sessions[0].id;

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();
    await session.openHandoffDialog(session1Id, profileB.id);

    const handoffDialog = session.handoffDialog();
    await expect(handoffDialog).toBeVisible({ timeout: 5_000 });
    await handoffDialog.getByTestId("handoff-destination-step").click();
    // Pick the first real destination under the default "Stay in current step".
    const destinationOption = testPage.getByRole("option").nth(1);
    await expect(destinationOption).toBeVisible({ timeout: 5_000 });
    const targetName = ((await destinationOption.textContent()) ?? "").trim();
    expect(targetName).not.toBe("");
    await destinationOption.click();

    await session.newSessionPromptInput().fill("/e2e:simple-message");
    await session.newSessionStartButton().click();
    await expect(handoffDialog).not.toBeVisible({ timeout: 15_000 });

    // The move runs through the normal workflow transition path, so the task
    // arrives at the chosen step.
    await expect(testPage.getByTestId(`workflow-step-${targetName}`)).toHaveAttribute(
      "aria-current",
      "step",
      { timeout: 30_000 },
    );

    // The move reused the handoff session as its destination: exactly one
    // non-initiator session exists and it is primary. A freshly created third
    // session, or the initiator becoming the destination, would fail here.
    let handoffId: string | undefined;
    await expect
      .poll(
        async () => {
          const { sessions: after } = await apiClient.listTaskSessions(task.id);
          const others = after.filter(({ id }) => id !== session1Id);
          if (others.length !== 1) return `others:${others.length}`;
          handoffId = others[0].id;
          return others[0].is_primary ? "primary" : "not-primary";
        },
        { timeout: 30_000, message: "Waiting for the moved task to settle on the handoff session" },
      )
      .toBe("primary");
    expect(handoffId).toBeDefined();
    expect(handoffId).not.toBe(session1Id);
  });
});

async function openResumeHandoffPanel(
  testPage: import("@playwright/test").Page,
): Promise<import("@playwright/test").Locator> {
  const control = testPage.getByTestId("resume-handoff-control");
  await expect(control).toBeVisible({ timeout: 20_000 });
  await control.click();
  const panel = testPage.getByTestId("resume-handoff-popover");
  await expect(panel).toBeVisible({ timeout: 5_000 });
  return panel;
}

test.describe("Resume with handoff control", () => {
  test("stays compact and opens the handoff panel", async ({ testPage, apiClient, seedData }) => {
    test.setTimeout(120_000);
    const { profileA } = await createProfiles(apiClient);
    await apiClient.saveUserSettings({ default_utility_agent_profile_id: profileA.id });

    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Resume Control Task",
      profileA.id,
      {
        description: "/e2e:simple-message",
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    await expect
      .poll(
        async () => {
          const { sessions } = await apiClient.listTaskSessions(task.id);
          return DONE_STATES.includes(sessions[0]?.state ?? "");
        },
        { timeout: 30_000, message: "Waiting for the session to settle" },
      )
      .toBe(true);

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();

    const control = testPage.getByTestId("resume-handoff-control");
    await expect(control).toBeVisible({ timeout: 20_000 });
    // No cache warning yet: the control is the compact icon form.
    await expect(control).not.toContainText("Resume with handoff");

    await control.click();
    const panel = testPage.getByTestId("resume-handoff-popover");
    await expect(panel).toBeVisible({ timeout: 5_000 });
    await expect(panel.getByTestId("resume-handoff-action")).toBeVisible();
    await expect(panel.getByTestId("handoff-instructions")).toBeVisible();
  });

  test("stays visible when the desktop toolbar collapses", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(120_000);
    const { profileA } = await createProfiles(apiClient);
    await apiClient.saveUserSettings({ default_utility_agent_profile_id: profileA.id });

    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Resume Collapsed Toolbar Task",
      profileA.id,
      {
        description: "/e2e:simple-message",
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    await expect
      .poll(
        async () => {
          const { sessions } = await apiClient.listTaskSessions(task.id);
          return DONE_STATES.includes(sessions[0]?.state ?? "");
        },
        { timeout: 30_000, message: "Waiting for the session to settle" },
      )
      .toBe(true);

    // A narrow-but-desktop width collapses the collapsible toolbar items; the
    // resume control lives outside them and must stay reachable.
    await testPage.setViewportSize({ width: 900, height: 800 });
    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();

    await expect(testPage.getByTestId("resume-handoff-control")).toBeVisible({
      timeout: 20_000,
    });
  });

  test("resumes with instructions and an attached session", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(120_000);
    const { profileA } = await createProfiles(apiClient);
    await apiClient.saveUserSettings({ default_utility_agent_profile_id: profileA.id });

    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Resume Options Task",
      profileA.id,
      {
        description: "/e2e:simple-message",
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    await expect
      .poll(
        async () => {
          const { sessions } = await apiClient.listTaskSessions(task.id);
          return DONE_STATES.includes(sessions[0]?.state ?? "");
        },
        { timeout: 30_000, message: "Waiting for the session to settle" },
      )
      .toBe(true);

    const { sessions } = await apiClient.listTaskSessions(task.id);
    const sourceId = sessions[0].id;
    const prior = await apiClient.seedTaskSession(task.id, {
      state: "WAITING_FOR_INPUT",
      sessionId: "resume-attach-prior",
      agentProfileId: profileA.id,
    });

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();

    const panel = await openResumeHandoffPanel(testPage);
    await panel.getByTestId("handoff-instructions").fill("Include the review constraints");
    await panel.getByTestId(`handoff-attach-${prior.session_id}`).click();

    const resumeRequest = testPage.waitForRequest(
      (request) =>
        request.method() === "POST" &&
        new URL(request.url()).pathname === `/api/v1/task-sessions/${sourceId}/resume-with-handoff`,
    );
    await panel.getByTestId("resume-handoff-action").click();

    expect((await resumeRequest).postDataJSON()).toMatchObject({
      instructions: "Include the review constraints",
      attached_session_ids: [prior.session_id],
      discovery: "none",
    });
  });
});

/** Usage totals whose newest event is ~55 minutes old: the "near expiry" band. */
function nearExpiryUsageBody(sessionId: string) {
  const lastEventAt = new Date(Date.now() - 55 * 60 * 1000).toISOString();
  return {
    scope: "session",
    scope_id: sessionId,
    tokens_in: 120,
    tokens_cached_read: 0,
    tokens_cached_write: 0,
    tokens_out: 20,
    tokens_thought: 0,
    tokens_total: 140,
    cost_subcents: 0,
    event_count: 1,
    estimated_event_count: 0,
    unpriced_event_count: 0,
    output_tokens_complete: true,
    first_event_at: lastEventAt,
    last_event_at: lastEventAt,
  };
}

test("warns near cache expiry with a labeled highlighted control", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  test.setTimeout(120_000);
  const { profileA } = await createProfiles(apiClient);
  await apiClient.saveUserSettings({ default_utility_agent_profile_id: profileA.id });
  await mockHandoffDraft(testPage);

  const task = await apiClient.createTaskWithAgent(
    seedData.workspaceId,
    "Resume Warning Task",
    profileA.id,
    {
      description: "/e2e:simple-message",
      workflow_id: seedData.workflowId,
      workflow_step_id: seedData.startStepId,
      repository_ids: [seedData.repositoryId],
    },
  );
  await expect
    .poll(
      async () => {
        const { sessions } = await apiClient.listTaskSessions(task.id);
        return DONE_STATES.includes(sessions[0]?.state ?? "");
      },
      { timeout: 30_000, message: "Waiting for the session to settle" },
    )
    .toBe(true);

  const { sessions } = await apiClient.listTaskSessions(task.id);
  const sessionId = sessions[0].id;
  await testPage.route(`**/api/v1/tasks/${task.id}/sessions/${sessionId}/usage`, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(nearExpiryUsageBody(sessionId)),
    });
  });

  await testPage.goto(`/t/${task.id}`);
  const session = new SessionPage(testPage);
  await session.waitForLoad();

  const control = testPage.getByTestId("resume-handoff-control");
  await expect(control).toBeVisible({ timeout: 20_000 });
  await expect(control).toContainText("Resume with handoff", { timeout: 20_000 });
});
