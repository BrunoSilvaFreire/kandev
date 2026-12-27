// This file starts with `mobile-` so Playwright runs it on the Pixel 5 project.
// Phone flow: Documents opens from the existing Panels picker as a full-height
// list, live-updates after committed writes, selects Plan through the mobile
// panel navigation, and routes section links into the Documents preview.
// @doc-scout 2026-12-21 agent=codex/gpt-6 session=kandev:3e81623c-618f-45ac-a50a-78dc84e484d2 task=3dee7fa6-ee2d-4138-b268-7ceb88d0622f
import { expect, type Page } from "@playwright/test";
import { test } from "../../fixtures/test-base";
import { SessionPage } from "../../pages/session-page";

const DOC_KEY = "spike";
const DOC_TITLE = "spike-report.md";
const DOC_BODY = "Mobile spike preview sentinel body.";

function mcpWriteDocument(args: {
  key: string;
  title: string;
  type: string;
  content: string;
}): string {
  return `e2e:mcp:kandev:write_task_document_kandev(${JSON.stringify({
    task_id: "{task_id}",
    document_key: args.key,
    title: args.title,
    type: args.type,
    content: args.content,
  })})`;
}

function mcpCreatePlan(content: string, title: string): string {
  return `e2e:mcp:kandev:create_task_plan_kandev(${JSON.stringify({
    task_id: "{task_id}",
    content,
    title,
  })})`;
}

async function waitForAgentText(session: SessionPage, expectedText: string) {
  await expect
    .poll(
      async () => {
        const matches = session.chat.getByText(expectedText, { exact: false });
        const count = await matches.count();
        for (let index = 0; index < count; index++) {
          if (await matches.nth(index).isVisible()) return true;
        }
        return false;
      },
      { timeout: 45_000, message: `agent output "${expectedText}" not visible` },
    )
    .toBe(true);
}

async function openMobileDocuments(page: Page) {
  const panelsButton = page.getByRole("button", { name: "Panels", exact: true });
  await expect(panelsButton).toBeVisible({ timeout: 15_000 });
  await panelsButton.tap();
  const documentsOption = page.getByTestId("mobile-documents-option");
  await expect(documentsOption).toBeVisible({ timeout: 10_000 });
  await documentsOption.tap();
  const list = page.getByTestId("mobile-documents-list");
  await expect(list).toBeVisible({ timeout: 10_000 });
  return list;
}

test.describe("Mobile task documents and Review", () => {
  test("A8: browse live Documents, compare the Plan and open section links on a phone", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(150_000);
    const script = [
      'e2e:thinking("Seeding mobile documents...")',
      mcpWriteDocument({
        key: "technical-design",
        title: "Technical design",
        type: "SPEC",
        content:
          "# Technical design\n\n## Catalog projection\n\nCatalog body sentinel.\n\n## Section references\n\nSection body sentinel.",
      }),
      mcpCreatePlan("Mobile plan v1", "Mobile plan"),
      'e2e:message("Mobile docs seeded.")',
    ].join("\n");
    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Mobile live documents and plan",
      seedData.agentProfileId,
      {
        description: script,
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    if (!task.session_id) throw new Error("createTaskWithAgent did not return a session_id");
    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();
    await waitForAgentText(session, "Mobile docs seeded.");
    await session.waitForChatIdle({ timeout: 45_000 });

    const doc = await apiClient.getTaskDocument(task.id, "technical-design");
    const baseRef = `kandev://task/${task.id}/session/${task.session_id}/document/${doc.document.id}`;
    await apiClient.wsRequest("task.plan.update", {
      task_id: task.id,
      content: `Mobile plan v2\n\nUse the [Catalog projection](${baseRef}#catalog-projection) to read the live document.`,
      created_by: "user",
    });
    await testPage.reload();
    await session.waitForLoad();

    let list = await openMobileDocuments(testPage);
    const row = testPage.getByTestId("document-row-technical-design");
    await expect(row).toContainText("Technical design");
    await expect(testPage.getByTestId("document-row-plan")).toBeVisible();

    await apiClient.writeTaskDocument(task.id, "technical-design", {
      type: "SPEC",
      title: "Technical design live",
      content:
        "# Technical design\n\n## Catalog projection\n\nUpdated catalog body sentinel.\n\n## Section references\n\nSection body sentinel.",
      author_kind: "agent",
      author_name: "Mobile Author",
    });
    await expect(row).toContainText("Technical design live", { timeout: 10_000 });

    await testPage.getByTestId("document-row-plan").tap();
    const planPanel = testPage.getByTestId("plan-panel");
    await expect(planPanel).toBeVisible({ timeout: 10_000 });
    const link = planPanel
      .locator(".ProseMirror")
      .getByRole("link", { name: "Catalog projection" });
    await expect(link).toBeVisible({ timeout: 15_000 });

    const compareButton = planPanel.getByTestId("plan-compare-revisions-button");
    await expect(compareButton).toBeEnabled({ timeout: 10_000 });
    await compareButton.tap();
    const dialog = testPage.getByTestId("plan-revision-diff-view");
    await expect(dialog).toBeVisible({ timeout: 5_000 });
    await expect(dialog).toContainText("Compare v1 → v2");
    await expect(dialog.getByTestId("plan-revision-diff-line").first()).toBeVisible({
      timeout: 5_000,
    });
    await testPage.getByTestId("plan-revision-diff-close").tap();
    await expect(dialog).toBeHidden();

    await link.tap();
    const preview = testPage.getByTestId("mobile-documents-preview");
    await expect(preview).toBeVisible({ timeout: 10_000 });
    await expect(testPage.getByTestId("task-document-review-body")).toContainText(
      "Updated catalog body sentinel.",
    );
    const heading = preview.locator('[data-heading-slug="catalog-projection"]');
    await expect(heading).toBeVisible();
    await expect(heading).toBeFocused({ timeout: 5_000 });
    await expect(testPage.getByTestId("document-section-unavailable")).toHaveCount(0);

    await testPage.getByTestId("mobile-documents-back").tap();
    list = testPage.getByTestId("mobile-documents-list");
    await expect(list).toBeVisible();
    await expect(row).toContainText("Technical design live");
  });

  test("opens Documents from Panels and previews a document with Back", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(90_000);

    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Mobile task documents review",
      seedData.agentProfileId,
      {
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    await apiClient.writeTaskDocument(task.id, DOC_KEY, {
      type: "SPIKE",
      title: DOC_TITLE,
      content: `# Spike\n\n${DOC_BODY}`,
    });

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();

    const panelsButton = testPage.getByRole("button", { name: "Panels", exact: true });
    await expect(panelsButton).toBeVisible({ timeout: 15_000 });
    await panelsButton.tap();

    const documentsOption = testPage.getByTestId("mobile-documents-option");
    await expect(documentsOption).toBeVisible({ timeout: 10_000 });
    expect((await documentsOption.boundingBox())?.height).toBeGreaterThanOrEqual(44);
    await documentsOption.tap();

    const list = testPage.getByTestId("mobile-documents-list");
    await expect(list).toBeVisible({ timeout: 10_000 });
    const row = testPage.getByTestId(`document-row-${DOC_KEY}`);
    await expect(row).toContainText(DOC_TITLE);
    expect((await row.boundingBox())?.height).toBeGreaterThanOrEqual(44);
    await row.tap();

    const preview = testPage.getByTestId("mobile-documents-preview");
    await expect(preview).toBeVisible({ timeout: 10_000 });
    await expect(testPage.getByTestId("task-document-review-body")).toContainText(DOC_BODY);

    const back = testPage.getByTestId("mobile-documents-back");
    await expect(back).toBeVisible();
    expect((await back.boundingBox())?.height).toBeGreaterThanOrEqual(44);
    await back.tap();

    await expect(list).toBeVisible();
    await expect(row).toContainText(DOC_TITLE);
  });
});
