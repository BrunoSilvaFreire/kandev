// Desktop flow: discover task documents in the metadata-only catalog, browse
// Plan and document history, compare revisions, follow section references, and
// refresh open surfaces after committed document changes.
// @doc-scout 2026-12-21 agent=codex/gpt-6 session=kandev:3e81623c-618f-45ac-a50a-78dc84e484d2 task=3dee7fa6-ee2d-4138-b268-7ceb88d0622f
import { expect, type Locator, type Page } from "@playwright/test";
import { test, type SeedData } from "../../fixtures/test-base";
import type { ApiClient } from "../../helpers/api-client";
import { SessionPage } from "../../pages/session-page";

const DOC_KEY = "architecture";
const DOC_TITLE = "architecture.md";
const DOC_BODY = "Review body sentinel for the architecture document.";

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

function mcpCreatePlan(content: string, title: string, expectedVersion?: string): string {
  const args: Record<string, string> = { task_id: "{task_id}", content, title };
  if (expectedVersion) args.expected_version = expectedVersion;
  return `e2e:mcp:kandev:create_task_plan_kandev(${JSON.stringify(args)})`;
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
        return session.planPanel.isVisible();
      },
      { timeout: 45_000, message: `agent output "${expectedText}" not visible` },
    )
    .toBe(true);
}

async function seedScriptTask(
  testPage: Page,
  apiClient: ApiClient,
  seedData: SeedData,
  options: { title: string; script: string; doneText: string },
) {
  const task = await apiClient.createTaskWithAgent(
    seedData.workspaceId,
    options.title,
    seedData.agentProfileId,
    {
      description: options.script,
      workflow_id: seedData.workflowId,
      workflow_step_id: seedData.startStepId,
      repository_ids: [seedData.repositoryId],
    },
  );
  if (!task.session_id) throw new Error("createTaskWithAgent did not return a session_id");
  await testPage.goto(`/t/${task.id}`);
  const session = new SessionPage(testPage);
  await session.waitForLoad();
  await waitForAgentText(session, options.doneText);
  await testPage.reload();
  await session.waitForLoad();
  await session.waitForChatIdle({ timeout: 45_000 });
  await session.waitForDockviewReady();
  return { task, session, sessionId: task.session_id };
}

async function openPlanPanel(session: SessionPage) {
  if (await session.planPanel.isVisible()) return;
  for (let attempt = 0; attempt < 3; attempt++) {
    try {
      await session.togglePlanMode();
    } catch {
      // Toggle not ready yet; retry after a short wait.
    }
    try {
      await session.planPanel.waitFor({ state: "visible", timeout: 5_000 });
      return;
    } catch {
      // Not visible yet; loop and try again.
    }
  }
  await expect(session.planPanel).toBeVisible({ timeout: 10_000 });
}

async function focusDocumentsPanel(testPage: Page, session: SessionPage) {
  await session.addPanelButton().click();
  await testPage.getByTestId("add-panel-documents-item").click();
  const documents = testPage.getByTestId("documents-panel");
  await expect(documents).toBeVisible({ timeout: 10_000 });
  return documents;
}

async function ensureRevisionsOpen(review: Locator) {
  const toggle = review.getByTestId("document-revisions-toggle");
  if ((await toggle.getAttribute("aria-expanded")) !== "true") {
    await toggle.click();
  }
}

test.describe("Task documents and Review", () => {
  test("A3: search and filter Documents with readable revision metadata and linked sources", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(150_000);
    const script = [
      'e2e:thinking("Seeding documents...")',
      mcpWriteDocument({
        key: "architecture",
        title: "Architecture design",
        type: "SPEC",
        content: "# Architecture\n\nNebula sentinel architecture body.",
      }),
      mcpWriteDocument({
        key: "spike",
        title: "Spike report",
        type: "SPIKE",
        content: "# Spike\n\nSpike body.",
      }),
      'e2e:message("Documents seeded.")',
    ].join("\n");
    const { task, session, sessionId } = await seedScriptTask(testPage, apiClient, seedData, {
      title: "Documents browse",
      script,
      doneText: "Documents seeded.",
    });
    await apiClient.writeTaskDocument(task.id, "legacy-notes", {
      type: "NOTES",
      title: "Legacy notes",
      content: "Legacy body sentinel",
      author_kind: "agent",
      author_name: "Reviewer",
    });

    const documents = await focusDocumentsPanel(testPage, session);
    const archWrapper = documents.getByTestId("document-row-wrapper-architecture");
    await expect(documents.getByTestId("document-row-architecture")).toContainText(
      "Architecture design · Revision 1",
    );
    await expect(archWrapper.getByTestId("artifact-type-badge")).toHaveText("SPEC");
    await expect(archWrapper.getByTestId("artifact-status-badge")).toHaveText("Current");
    await expect(archWrapper.getByTestId("artifact-author-badge")).not.toHaveText("Unknown author");
    await expect(archWrapper.getByTestId("artifact-timestamps")).toContainText("Created");
    const source = archWrapper.getByTestId("document-source-architecture");
    await expect(source).toHaveText("Source session");
    await expect(source).toHaveAttribute("href", `/t/${task.id}?sessionId=${sessionId}`);

    const legacyWrapper = documents.getByTestId("document-row-wrapper-legacy-notes");
    await expect(legacyWrapper.getByTestId("artifact-author-badge")).toHaveText("Reviewer");
    await expect(legacyWrapper.getByTestId("artifact-status-badge")).toHaveText("Current");
    const legacySource = legacyWrapper.getByTestId("document-source-legacy-notes");
    await expect(legacySource).toHaveText("Unknown source");
    expect(await legacySource.evaluate((element) => element.tagName)).toBe("SPAN");

    const search = documents.getByTestId("artifact-search-input");
    await search.fill("Spike report");
    await expect(documents.getByTestId("document-row-spike")).toBeVisible();
    await expect(documents.getByTestId("document-row-architecture")).toHaveCount(0);
    await expect(documents.getByTestId("artifact-scope-note")).toHaveText(
      "Searches current saved text",
    );

    await search.fill("Nebula sentinel architecture body");
    await expect(documents.getByTestId("document-row-architecture")).toBeVisible({
      timeout: 10_000,
    });
    await expect(documents.getByTestId("document-row-spike")).toHaveCount(0);

    await search.fill("zzz-no-such-document");
    await expect(documents.getByText("No matching documents")).toBeVisible({ timeout: 10_000 });
    await documents.getByTestId("documents-empty-clear-filters").click();
    await expect(documents.getByTestId("document-row-architecture")).toBeVisible();
    await expect(documents.getByTestId("document-row-legacy-notes")).toBeVisible();

    await documents.getByTestId("artifact-type-filter").selectOption("spike");
    await expect(documents.getByTestId("document-row-spike")).toBeVisible();
    await expect(documents.getByTestId("document-row-architecture")).toHaveCount(0);
    await documents.getByTestId("artifact-clear-filters").click();

    await documents.getByTestId("artifact-source-filter").selectOption("unknown");
    await expect(documents.getByTestId("document-row-legacy-notes")).toBeVisible();
    await expect(documents.getByTestId("document-row-architecture")).toHaveCount(0);
    await documents.getByTestId("artifact-source-filter").selectOption(sessionId);
    await expect(documents.getByTestId("document-row-architecture")).toBeVisible();
    await expect(documents.getByTestId("document-row-spike")).toBeVisible();
    await expect(documents.getByTestId("document-row-legacy-notes")).toHaveCount(0);

    await documents.getByTestId("artifact-author-filter").selectOption("agent:reviewer");
    await expect(documents.getByTestId("document-row-legacy-notes")).toBeVisible();
    await expect(documents.getByTestId("document-row-architecture")).toHaveCount(0);
    await documents.getByTestId("artifact-clear-filters").click();

    await documents.getByTestId("artifact-sort-select").selectOption("title-asc");
    await expect
      .poll(async () =>
        documents
          .locator('[data-testid^="document-row-wrapper-"]')
          .evaluateAll((nodes) => nodes.map((node) => node.getAttribute("data-testid"))),
      )
      .toEqual([
        "document-row-wrapper-architecture",
        "document-row-wrapper-legacy-notes",
        "document-row-wrapper-spike",
      ]);
  });

  test("A4: browse and filter Plan and document history including legacy rows", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(150_000);
    const script = [
      'e2e:thinking("Seeding history...")',
      mcpCreatePlan("## Plan\n\nFirst revision", "Delivery plan"),
      "e2e:delay(2500)",
      mcpCreatePlan("## Plan\n\nSecond revision", "Delivery plan", "{plan_version}"),
      mcpWriteDocument({
        key: "design",
        title: "Design doc",
        type: "SPEC",
        content: "# Design\n\nLinked design body.",
      }),
      'e2e:message("History seeded.")',
    ].join("\n");
    const { task, session, sessionId } = await seedScriptTask(testPage, apiClient, seedData, {
      title: "History browse",
      script,
      doneText: "History seeded.",
    });
    await apiClient.writeTaskDocument(task.id, "legacy-notes", {
      type: "NOTES",
      title: "Legacy notes",
      content: "Legacy v1",
      author_kind: "agent",
      author_name: "Legacy Author",
    });
    await apiClient.writeTaskDocument(task.id, "legacy-notes", {
      type: "NOTES",
      title: "Legacy notes",
      content: "Legacy v2",
      author_kind: "agent",
      author_name: "Second Author",
    });

    await openPlanPanel(session);
    await expect(session.planPanel).toContainText("Second revision", { timeout: 15_000 });
    await session.openRewind();
    await expect(session.revisionRows()).toHaveCount(2, { timeout: 10_000 });
    const row2 = session.revisionRow(2);
    const row1 = session.revisionRow(1);
    await expect(row2.getByTestId("plan-revision-current-badge")).toBeVisible();
    await expect(row1.getByTestId("artifact-status-badge")).toHaveText("Superseded");
    const planSource = row2.getByTestId("plan-revision-source-action");
    await expect(planSource).toHaveText("Source session");
    await expect(planSource).toHaveAttribute("href", `/t/${task.id}?sessionId=${sessionId}`);

    const history = session.revisionsPopover();
    const search = history.getByTestId("plan-history-artifact-search-input");
    await search.fill("Revision 1");
    await expect(session.revisionRow(1)).toBeVisible();
    await expect(session.revisionRow(2)).toHaveCount(0);
    await history.getByTestId("plan-history-artifact-clear-filters").click();

    await history.getByTestId("plan-history-artifact-status-filter").selectOption("superseded");
    await expect(session.revisionRow(1)).toBeVisible();
    await expect(session.revisionRow(2)).toHaveCount(0);
    await history.getByTestId("plan-history-artifact-status-filter").selectOption("current");
    await expect(session.revisionRow(2)).toBeVisible();
    await expect(session.revisionRow(1)).toHaveCount(0);
    await history.getByTestId("plan-history-artifact-clear-filters").click();

    await history.getByTestId("plan-history-artifact-source-filter").selectOption("unknown");
    await expect(history.getByText("No matching revisions")).toBeVisible();
    await history.getByTestId("plan-history-artifact-clear-filters").click();
    await history.getByTestId("plan-history-artifact-source-filter").selectOption(sessionId);
    await expect(session.revisionRows()).toHaveCount(2);
    await history.getByTestId("plan-history-artifact-clear-filters").click();

    await testPage.keyboard.press("Escape");
    await expect(history).toBeHidden();

    let documents = await focusDocumentsPanel(testPage, session);
    await documents.getByTestId("document-row-design").click();
    const review = testPage.getByTestId("task-document-review");
    await expect(review).toBeVisible({ timeout: 10_000 });
    await expect(testPage.getByTestId("task-document-review-body")).toContainText(
      "Linked design body.",
    );
    await ensureRevisionsOpen(review);
    await expect(review.getByTestId("document-revision-row")).toHaveCount(1);
    const designRevision = review.getByTestId("document-revision-row").first();
    await expect(designRevision.getByTestId("revision-source-action")).toHaveText("Source session");
    await expect(designRevision.getByTestId("revision-source-action")).toHaveAttribute(
      "href",
      `/t/${task.id}?sessionId=${sessionId}`,
    );
    await review.getByTestId("revisions-artifact-status-filter").selectOption("superseded");
    await expect(review.getByText("No matching revisions")).toBeVisible();
    await review.getByTestId("revisions-artifact-clear-filters").click();

    documents = await focusDocumentsPanel(testPage, session);
    await documents.getByTestId("document-row-legacy-notes").click();
    await expect(testPage.getByTestId("task-document-review-body")).toContainText("Legacy v2", {
      timeout: 10_000,
    });
    await ensureRevisionsOpen(testPage.getByTestId("task-document-review"));
    const legacyRows = testPage.getByTestId("document-revision-row");
    await expect(legacyRows).toHaveCount(2);
    const legacyNewest = legacyRows.filter({ hasText: "Revision 2" });
    const legacyOlder = legacyRows.filter({ hasText: "Revision 1" });
    await expect(legacyNewest).toContainText("Current");
    await expect(legacyNewest).toContainText("Second Author");
    await expect(legacyNewest).toContainText("Unknown source");
    await expect(legacyOlder).toContainText("Superseded");
    await expect(legacyOlder).toContainText("Legacy Author");
    await expect(legacyOlder).toContainText("Unknown source");
    await expect(legacyNewest.getByTestId("revision-source-action")).toHaveText("Unknown source");

    await testPage.getByTestId("revisions-artifact-status-filter").selectOption("superseded");
    await expect(legacyRows).toHaveCount(1);
    await expect(legacyRows.first()).toContainText("Revision 1");
    await testPage.getByTestId("revisions-artifact-search-input").fill("Second Author");
    await expect(testPage.getByText("No matching revisions")).toBeVisible();
    await testPage.getByTestId("revisions-artifact-clear-filters").click();
    await expect(legacyRows).toHaveCount(2);
    await testPage.getByTestId("revisions-artifact-source-filter").selectOption("unknown");
    await expect(legacyRows).toHaveCount(2);
    await testPage.getByTestId("revisions-artifact-source-filter").selectOption(sessionId);
    await expect(testPage.getByText("No matching revisions")).toBeVisible();
    await testPage.getByTestId("revisions-artifact-clear-filters").click();
    await expect(legacyRows).toHaveCount(2);
  });

  test("A6: open and focus an authorized technical-design section from the Plan", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(150_000);
    const script = [
      'e2e:thinking("Seeding technical design...")',
      mcpWriteDocument({
        key: "technical-design",
        title: "Technical design",
        type: "SPEC",
        content:
          "# Technical design\n\nIntro paragraph.\n\n## Catalog projection\n\nCatalog projection body sentinel.\n\n## Section references\n\nSection references body sentinel.",
      }),
      'e2e:message("Technical design seeded.")',
    ].join("\n");
    const { task, session, sessionId } = await seedScriptTask(testPage, apiClient, seedData, {
      title: "Plan section reference",
      script,
      doneText: "Technical design seeded.",
    });
    const doc = await apiClient.getTaskDocument(task.id, "technical-design");
    const baseRef = `kandev://task/${task.id}/session/${sessionId}/document/${doc.document.id}`;
    const planContent = [
      "# Implementation plan",
      "",
      `Use the [technical design's Catalog projection](${baseRef}#catalog-projection) to interpret the document list.`,
      "",
      `Failure handling is recorded under [Section references](${baseRef}#section-references).`,
    ].join("\n");
    await apiClient.wsRequest("task.plan.create", {
      task_id: task.id,
      content: planContent,
      title: "Implementation plan",
    });
    await expect
      .poll(async () => (await apiClient.getTaskPlan(task.id))?.content ?? "")
      .toContain("catalog-projection");

    await openPlanPanel(session);
    const link = session.planPanel
      .locator(".ProseMirror")
      .getByRole("link", { name: "technical design's Catalog projection" });
    await expect(link).toBeVisible({ timeout: 15_000 });
    await link.click();

    await expect
      .poll(() => new URL(testPage.url()).searchParams.get("documentHeading"))
      .toBe("catalog-projection");
    const review = testPage.getByTestId("task-document-review");
    await expect(review).toBeVisible({ timeout: 10_000 });
    await expect(testPage.getByTestId("task-document-review-body")).toContainText(
      "Catalog projection body sentinel.",
    );
    const heading = review.locator('[data-heading-slug="catalog-projection"]');
    await expect(heading).toBeVisible();
    await expect(heading).toBeFocused({ timeout: 5_000 });
    await expect(testPage.getByTestId("document-section-unavailable")).toHaveCount(0);
  });

  test("A9: refresh open Documents and Review after publication, edits and deletion", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    test.setTimeout(150_000);
    const script = ['e2e:message("Live refresh ready.")'].join("\n");
    const { task, session } = await seedScriptTask(testPage, apiClient, seedData, {
      title: "Live document refresh",
      script,
      doneText: "Live refresh ready.",
    });
    await apiClient.writeTaskDocument(task.id, "refresh-doc", {
      type: "SPEC",
      title: "Refresh doc",
      content: "Initial body sentinel",
      author_kind: "agent",
      author_name: "Initial Author",
    });
    await apiClient.writeTaskDocument(task.id, "other-doc", {
      type: "NOTES",
      title: "Other doc",
      content: "Other body",
    });

    const documents = await focusDocumentsPanel(testPage, session);
    await expect(documents.getByTestId("document-row-refresh-doc")).toBeVisible();
    await documents.getByTestId("artifact-search-input").fill("Refresh");
    await documents.getByTestId("artifact-type-filter").selectOption("spec");
    await expect(documents.getByTestId("document-row-refresh-doc")).toBeVisible();
    await expect(documents.getByTestId("document-row-other-doc")).toHaveCount(0);

    await apiClient.writeTaskDocument(task.id, "refresh-companion", {
      type: "SPEC",
      title: "Refresh companion",
      content: "Companion body",
      author_kind: "agent",
      author_name: "Companion Author",
    });
    await expect(documents.getByTestId("document-row-refresh-companion")).toBeVisible({
      timeout: 10_000,
    });
    await expect(documents.getByTestId("artifact-search-input")).toHaveValue("Refresh");
    await expect(documents.getByTestId("artifact-type-filter")).toHaveValue("spec");

    await documents.getByTestId("document-row-refresh-doc").click();
    await expect(testPage.getByTestId("task-document-review")).toBeVisible({ timeout: 10_000 });
    await expect(testPage.getByTestId("task-document-review-body")).toContainText(
      "Initial body sentinel",
    );

    await apiClient.writeTaskDocument(task.id, "refresh-doc", {
      type: "SPEC",
      title: "Refresh doc updated",
      content: "Updated body sentinel",
      author_kind: "user",
    });
    await expect(testPage.getByTestId("task-document-review-body")).toContainText(
      "Updated body sentinel",
      { timeout: 10_000 },
    );
    await expect(testPage.getByTestId("task-document-review")).toContainText("Refresh doc updated");
    await expect(documents.getByTestId("document-row-refresh-doc")).toContainText(
      "Refresh doc updated",
    );
    await expect(documents.getByTestId("artifact-search-input")).toHaveValue("Refresh");
    await expect(documents.getByTestId("artifact-type-filter")).toHaveValue("spec");

    await apiClient.deleteTaskDocument(task.id, "refresh-doc");
    await expect(testPage.getByText("Document unavailable")).toBeVisible({ timeout: 10_000 });
    await expect(testPage.getByTestId("task-document-review-body")).toHaveCount(0);
    await expect(testPage.getByTestId("document-return-to-documents")).toBeVisible();
    await expect(documents.getByTestId("document-row-refresh-doc")).toHaveCount(0);
    await expect(documents.getByTestId("document-row-refresh-companion")).toHaveCount(1);

    await apiClient.writeTaskDocument(task.id, "refresh-doc", {
      type: "SPEC",
      title: "Refresh doc recreated",
      content: "Recreated body sentinel",
      author_kind: "agent",
      author_name: "Restored Author",
    });
    await expect(testPage.getByTestId("task-document-review-body")).toContainText(
      "Recreated body sentinel",
      { timeout: 10_000 },
    );
    await expect(documents.getByTestId("document-row-refresh-doc")).toContainText(
      "Refresh doc recreated",
    );
    await expect(documents.getByTestId("artifact-search-input")).toHaveValue("Refresh");
  });

  test("opens a catalog document in the read-only Review surface", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Task documents review",
      seedData.agentProfileId,
      {
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    await apiClient.writeTaskDocument(task.id, DOC_KEY, {
      type: "SPEC",
      title: DOC_TITLE,
      content: `# Architecture\n\n${DOC_BODY}`,
    });

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();
    await session.waitForDockviewReady();

    await session.addPanelButton().click();
    await testPage.getByTestId("add-panel-documents-item").click();

    const documents = testPage.getByTestId("documents-panel");
    await expect(documents).toBeVisible();
    await expect(documents.getByTestId(`document-row-${DOC_KEY}`)).toContainText(DOC_TITLE);

    await documents.getByTestId(`document-row-${DOC_KEY}`).click();

    const review = testPage.getByTestId("task-document-review");
    await expect(review).toBeVisible();
    await expect(testPage.getByTestId("task-document-review-body")).toContainText(DOC_BODY);

    // Legacy/unknown provenance is explicit, never inferred from the task.
    await expect(testPage.getByTestId("document-source-label")).toHaveText("Unknown source");

    // The Review surface is read-only: no plan save control appears inside it.
    await expect(review.getByRole("button", { name: "Save" })).toHaveCount(0);
  });

  test("selects document text into a pending chat comment chip", async ({
    testPage,
    apiClient,
    seedData,
  }) => {
    const task = await apiClient.createTaskWithAgent(
      seedData.workspaceId,
      "Task document selection",
      seedData.agentProfileId,
      {
        workflow_id: seedData.workflowId,
        workflow_step_id: seedData.startStepId,
        repository_ids: [seedData.repositoryId],
      },
    );
    await apiClient.writeTaskDocument(task.id, DOC_KEY, {
      type: "SPEC",
      title: DOC_TITLE,
      content: `# Architecture\n\n${DOC_BODY}`,
    });

    await testPage.goto(`/t/${task.id}`);
    const session = new SessionPage(testPage);
    await session.waitForLoad();
    await session.waitForDockviewReady();

    await session.addPanelButton().click();
    await testPage.getByTestId("add-panel-documents-item").click();
    const documents = testPage.getByTestId("documents-panel");
    await expect(documents).toBeVisible();
    await documents.getByTestId(`document-row-${DOC_KEY}`).click();

    const body = testPage.getByTestId("task-document-review-body");
    await expect(body).toContainText(DOC_BODY);
    await body.selectText();
    await body.dispatchEvent("mouseup");

    const composer = testPage.getByTestId("document-selection-popover");
    await expect(composer).toBeVisible();
    await testPage.getByTestId("document-selection-input").fill("confirm the retry limit");
    await testPage.getByTestId("document-selection-add").click();

    // The selection becomes a pending chip in the chat composer, ready to send.
    await session.showSessionContext();
    await expect(testPage.getByText("Document comment (1)")).toBeVisible();
  });
});
