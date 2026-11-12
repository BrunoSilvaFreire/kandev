import { test, expect } from "../../fixtures/test-base";
import { dwell } from "../../helpers/causal-waits";
import { SessionPage } from "../../pages/session-page";

const DONE_STATES = ["COMPLETED", "WAITING_FOR_INPUT"];
const HANDOFF_SUMMARY = "Mobile handoff summary: completed the prior session work.";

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
  const profileA = await apiClient.createAgentProfile(agentId, "Mobile Handoff A", {
    model: "mock-fast",
  });
  const profileB = await apiClient.createAgentProfile(agentId, "Mobile Handoff B", {
    model: "mock-slow",
  });
  return { profileA, profileB, agentName: agents[0].name };
}

test.describe("Session handoff on mobile", () => {
  test("opens handoff dialog from mobile session actions menu", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(120_000);

    const { profileA, profileB, agentName } = await createProfiles(apiClient);
    const getDraftRequestCount = await mockHandoffDraft(testPage);

    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Mobile Handoff Task",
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
        { timeout: 30_000 },
      )
      .toBe(true);

    const { sessions } = await apiClient.listTaskSessions(task.id);
    const session1Id = sessions[0].id;

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();

    const activeSessionPill = testPage.getByTestId("mobile-sessions-pill");
    await expect(activeSessionPill.getByTestId("mobile-session-agent-icon")).toHaveAttribute(
      "data-agent-name",
      agentName,
    );

    await session.openMobileHandoffDialog(session1Id, profileB.id);

    const handoffDialog = session.handoffDialog();
    await expect(handoffDialog).toBeVisible({ timeout: 5_000 });
    await expect(handoffDialog).toContainText("Hand off to");
    await expect(handoffDialog).toContainText("Mobile Handoff B");

    const prompt = session.newSessionPromptInput();
    const contextTrigger = handoffDialog.locator("button").filter({ hasText: "Blank" });
    await expect(contextTrigger).toBeVisible();
    await expect(prompt).toHaveValue("");
    await expect(session.newSessionStartButton()).toBeDisabled();
    await expect
      .poll(() =>
        testPage.evaluate(
          () => document.documentElement.scrollWidth <= document.documentElement.clientWidth,
        ),
      )
      .toBe(true);
    await dwell(
      testPage,
      500,
      "negative-assertion",
      "prove opening a mobile handoff does not invoke the summary utility",
    );
    expect(getDraftRequestCount()).toBe(0);

    await contextTrigger.tap();
    const summaryOption = testPage.getByRole("option", { name: /Mobile Handoff A/ });
    await expect(summaryOption).toBeVisible();
    await summaryOption.tap();
    await expect(prompt).toHaveValue(HANDOFF_SUMMARY, { timeout: 15_000 });
    await expect.poll(getDraftRequestCount).toBe(1);

    await handoffDialog.getByRole("button", { name: "Cancel" }).tap();
    await expect(handoffDialog).not.toBeVisible({ timeout: 5_000 });
    await testPage.keyboard.press("Escape");
    await expect(testPage.getByRole("dialog", { name: "Sessions" })).not.toBeVisible();

    await session.openMobileHandoffDialog(session1Id, profileB.id);
    await expect(session.handoffDialog()).toBeVisible({ timeout: 5_000 });
    await expect(session.newSessionPromptInput()).toHaveValue("");
    await expect(
      session.handoffDialog().locator("button").filter({ hasText: "Blank" }),
    ).toBeVisible();
    expect(getDraftRequestCount()).toBe(1);

    await session.newSessionPromptInput().fill("/e2e:simple-message");
    await session.newSessionStartButton().tap();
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
        { timeout: 30_000, message: "Waiting for mobile handoff session to be created" },
      )
      .toBe("/e2e:simple-message");

    const { sessions: updated } = await apiClient.listTaskSessions(task.id);
    const handoffSession = updated.find(({ id }) => id !== session1Id);
    expect(handoffSession?.id).toBe(handoffSessionId);
    expect(handoffSession?.agent_profile_id).toBe(profileB.id);
    expect(getDraftRequestCount()).toBe(1);
  });
});

test.describe("Resume with handoff on mobile", () => {
  test("shows the resume control and opens the handoff drawer", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(120_000);
    const { profileA } = await createProfiles(apiClient);
    await apiClient.saveUserSettings({ default_utility_agent_profile_id: profileA.id });

    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Mobile Resume Control Task",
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
        { timeout: 30_000, message: "Waiting for the mobile session to settle" },
      )
      .toBe(true);

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();

    const control = testPage.getByTestId("resume-handoff-control");
    await expect(control).toBeVisible({ timeout: 20_000 });
    await control.tap();

    const drawer = testPage.getByTestId("resume-handoff-drawer");
    await expect(drawer).toBeVisible({ timeout: 5_000 });
    await expect(drawer.getByTestId("resume-handoff-action")).toBeVisible();
    await expect(drawer.getByTestId("handoff-instructions")).toBeVisible();
  });
});

test.describe("Resume with handoff options on mobile", () => {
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
      "Mobile Resume Options Task",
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
        { timeout: 30_000, message: "Waiting for the mobile session to settle" },
      )
      .toBe(true);

    const { sessions } = await apiClient.listTaskSessions(task.id);
    const sourceId = sessions[0].id;
    const prior = await apiClient.seedTaskSession(task.id, {
      state: "WAITING_FOR_INPUT",
      sessionId: "mobile-resume-attach-prior",
      agentProfileId: profileA.id,
    });

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();

    const control = testPage.getByTestId("resume-handoff-control");
    await expect(control).toBeVisible({ timeout: 20_000 });
    await control.tap();

    const drawer = testPage.getByTestId("resume-handoff-drawer");
    await expect(drawer).toBeVisible({ timeout: 5_000 });
    await drawer.getByTestId("handoff-instructions").fill("Include the mobile constraints");
    await drawer.getByTestId(`handoff-attach-${prior.session_id}`).tap();

    const resumeRequest = testPage.waitForRequest(
      (request) =>
        request.method() === "POST" &&
        new URL(request.url()).pathname === `/api/v1/task-sessions/${sourceId}/resume-with-handoff`,
    );
    await drawer.getByTestId("resume-handoff-action").tap();

    expect((await resumeRequest).postDataJSON()).toMatchObject({
      instructions: "Include the mobile constraints",
      attached_session_ids: [prior.session_id],
      discovery: "none",
    });
  });
});

test("highlights the resume control near cache expiry on mobile", async ({
  testPage,
  apiClient,
  seedData,
}) => {
  test.setTimeout(120_000);
  const { profileA } = await createProfiles(apiClient);
  await apiClient.saveUserSettings({ default_utility_agent_profile_id: profileA.id });

  const task = await apiClient.createTaskWithAgent(
    seedData.workspaceId,
    "Mobile Resume Warning Task",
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
      { timeout: 30_000, message: "Waiting for the mobile session to settle" },
    )
    .toBe(true);

  const { sessions } = await apiClient.listTaskSessions(task.id);
  const sessionId = sessions[0].id;
  const lastEventAt = new Date(Date.now() - 55 * 60 * 1000).toISOString();
  await testPage.route(`**/api/v1/tasks/${task.id}/sessions/${sessionId}/usage`, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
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
      }),
    });
  });

  await testPage.goto(`/t/${task.id}`);
  const session = new SessionPage(testPage);
  await session.waitForLoad();

  const control = testPage.getByTestId("resume-handoff-control");
  await expect(control).toBeVisible({ timeout: 20_000 });
  await expect(control).toContainText("Resume with handoff", { timeout: 20_000 });
});
