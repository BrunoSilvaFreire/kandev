import type { TaskDocumentDetail, TaskDocumentRevision } from "@/lib/types/task-document";
import type { ArtifactListRow } from "@/lib/task-artifact-discovery";
import { artifactTypeDisplayLabel, normalizeArtifactTypeKey } from "@/lib/task-artifact-discovery";
import type { useArtifactProvenance } from "@/hooks/domains/task/use-artifact-provenance";

type Provenance = ReturnType<typeof useArtifactProvenance>;

/** Builds the revision-history rows shared by filtering, badges and source links. */
export function buildDocumentRevisionRows(
  detail: TaskDocumentDetail,
  revisions: readonly TaskDocumentRevision[],
  provenance: Provenance,
  t: (key: string, options?: Record<string, unknown>) => string,
): ArtifactListRow[] {
  const headRevision =
    detail.latest_revision_number > 0
      ? detail.latest_revision_number
      : Math.max(0, ...revisions.map((revision) => revision.revision_number));
  return revisions.map((revision) => {
    const source = provenance.resolveGeneralSource(
      revision.source_task_id,
      revision.source_session_id,
    );
    const author = provenance.resolveAuthor(
      revision.author_kind,
      revision.author_name,
      source.session?.id,
    );
    const status = revision.revision_number === headRevision ? "current" : "superseded";
    const statusLabel =
      status === "current" ? t("task:artifactStatusCurrent") : t("task:artifactStatusSuperseded");
    const revisionLabel = t("task:revisionNumber", { number: revision.revision_number });
    const searchKey = [
      revision.title,
      revisionLabel,
      author.authorLabel,
      source.sourceLabel,
      statusLabel,
    ]
      .filter(Boolean)
      .join(" ");
    return {
      id: revision.id,
      title: revision.title,
      searchKey,
      revisionNumber: revision.revision_number,
      typeKey: normalizeArtifactTypeKey(detail.type),
      typeLabel: artifactTypeDisplayLabel(detail.type, t),
      status,
      createdAt: revision.created_at,
      updatedAt: revision.updated_at,
      authorKey: author.authorKey,
      authorLabel: author.authorLabel,
      sourceTaskId: source.sourceTaskId,
      sourceSessionId: source.sourceSessionId,
      sourceLabel: source.sourceLabel,
      sourceHref: source.sourceHref,
      sourceDocumentKey: detail.key,
      sourceRevisionId: revision.id,
    };
  });
}
