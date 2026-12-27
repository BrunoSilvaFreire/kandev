import { StateHydrator } from "@/components/state-hydrator";
import {
  type FetchedSessionData,
  extractInitialRepositories,
  extractInitialScripts,
  fetchSessionDataForTask,
} from "@/lib/ssr/session-page-state";
import { KanbanTaskShell } from "@/app/tasks/[id]/kanban-task-shell";
import { RetainedManagedConversationTranscript } from "@/components/plugins/retained-managed-conversation-transcript";
import { isDetachedManagedConversation } from "@/lib/plugins/retained-managed-conversation";

/**
 * `/t/:taskId` — canonical kanban task detail route.
 */
export default async function TaskPage({
  params,
  searchParams,
}: {
  params: Promise<{ taskId: string }>;
  searchParams: Promise<{
    layout?: string;
    simple?: string;
    mode?: string;
    documentRef?: string;
    documentSourceSession?: string;
    documentHeading?: string;
    messageRef?: string;
    messageSession?: string;
  }>;
}) {
  const { taskId } = await params;
  const search = await searchParams;

  let fetchedData: FetchedSessionData | null = null;
  try {
    fetchedData = await fetchSessionDataForTask(taskId);
  } catch (error) {
    console.warn(
      "Could not SSR /t/:taskId (client will load via WebSocket):",
      error instanceof Error ? error.message : String(error),
    );
  }

  const { task, sessionId, initialState, initialTerminals } = fetchedData ?? {
    task: null,
    sessionId: null,
    initialState: null,
    initialTerminals: [],
  };

  return (
    <>
      {initialState ? (
        <StateHydrator initialState={initialState} sessionId={sessionId ?? undefined} />
      ) : null}
      {task && isDetachedManagedConversation(task) ? (
        <RetainedManagedConversationTranscript task={task} sessionId={sessionId} />
      ) : (
        <KanbanTaskShell
          task={task}
          taskId={taskId}
          sessionId={sessionId}
          initialRepositories={extractInitialRepositories(initialState, task)}
          initialScripts={extractInitialScripts(initialState, task)}
          initialTerminals={initialTerminals}
          defaultLayouts={{}}
          initialLayout={search.layout}
          urlSimple={search.simple}
          urlMode={search.mode}
          documentReferenceId={search.documentRef}
          documentReferenceSessionId={search.documentSourceSession}
          documentHeading={search.documentHeading}
          messageReferenceId={search.messageRef}
          messageReferenceSessionId={search.messageSession}
        />
      )}
    </>
  );
}
