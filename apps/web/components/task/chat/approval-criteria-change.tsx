"use client";

import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import type { ClarificationApprovalMeta } from "@/lib/types/http";

type CriteriaChange = NonNullable<ClarificationApprovalMeta["criteria_change"]>;
type ApprovalCriterion = CriteriaChange["old_criteria"][number];

function sameEvidenceSubject(left: ApprovalCriterion, right: ApprovalCriterion): boolean {
  return (
    left.evidence_subject.kind === right.evidence_subject.kind &&
    left.evidence_subject.id === right.evidence_subject.id
  );
}

function isUnchanged(previous: ApprovalCriterion, next: ApprovalCriterion | undefined): boolean {
  if (!next) return false;
  return next.description === previous.description && sameEvidenceSubject(previous, next);
}

/**
 * ApprovalCriteriaChange renders the proposed completion-criteria diff: each
 * existing criterion as unchanged, modified, or removed, then the additions,
 * with the evidence impact stated for every row.
 */
export function ApprovalCriteriaChange({ change }: { change: CriteriaChange }) {
  const { t } = useTranslation();
  const oldById = new Map(change.old_criteria.map((item) => [item.id, item]));
  const nextById = new Map(change.proposed_criteria.map((item) => [item.id, item]));

  return (
    <section
      className="space-y-2 rounded-md border p-3"
      aria-label={t("task:approvalCriteriaChange", { revision: change.expected_revision })}
    >
      <p className="text-xs font-medium">
        {t("task:approvalCriteriaChange", { revision: change.expected_revision })}
      </p>
      <p className="text-xs text-muted-foreground">{change.rationale}</p>
      {change.old_criteria.map((item) => (
        <ExistingCriterion key={item.id} item={item} next={nextById.get(item.id)} />
      ))}
      {change.proposed_criteria
        .filter((item) => !oldById.has(item.id))
        .map((item) => (
          <AddedCriterion key={item.id} item={item} />
        ))}
      {change.proposed_criteria.length === 0 ? (
        <p role="alert" className="text-xs font-semibold">
          {t("task:approvalCriteriaFullRemoval")}
        </p>
      ) : null}
    </section>
  );
}

function ExistingCriterion({
  item,
  next,
}: {
  item: ApprovalCriterion;
  next: ApprovalCriterion | undefined;
}) {
  const { t } = useTranslation();
  const unchanged = isUnchanged(item, next);
  const evidenceSubjectChanged = next !== undefined && !sameEvidenceSubject(item, next);

  return (
    <div className="rounded border p-2 text-xs">
      <div className="font-medium">
        {item.id}: {criterionStatusLabel(t, unchanged, next)}
      </div>
      <div>
        {t("task:approvalCriteriaOld")}: {item.description}
      </div>
      {next ? (
        <div>
          {t("task:approvalCriteriaNew")}: {next.description}
        </div>
      ) : null}
      {evidenceSubjectChanged && next ? (
        <div className="text-muted-foreground">
          {t("task:approvalCriteriaEvidenceSubjectOld")}:{" "}
          {t("task:approvalCriteriaEvidenceSubjectValue", item.evidence_subject)}
        </div>
      ) : null}
      {evidenceSubjectChanged && next ? (
        <div className="text-muted-foreground">
          {t("task:approvalCriteriaEvidenceSubjectNew")}:{" "}
          {t("task:approvalCriteriaEvidenceSubjectValue", next.evidence_subject)}
        </div>
      ) : null}
      <p className="text-muted-foreground">{evidenceImpactLabel(t, unchanged, next)}</p>
    </div>
  );
}

function AddedCriterion({ item }: { item: ApprovalCriterion }) {
  const { t } = useTranslation();
  return (
    <div className="rounded border p-2 text-xs">
      <div className="font-medium">
        {item.id}: {t("task:approvalCriteriaAdded")}
      </div>
      <div>
        {t("task:approvalCriteriaNew")}: {item.description}
      </div>
      <p className="text-muted-foreground">{t("task:approvalCriteriaEvidenceRequired")}</p>
    </div>
  );
}

function criterionStatusLabel(
  t: TFunction,
  unchanged: boolean,
  next: ApprovalCriterion | undefined,
): string {
  if (unchanged) return t("task:approvalCriteriaUnchanged");
  if (next) return t("task:approvalCriteriaModified");
  return t("task:approvalCriteriaRemoved");
}

function evidenceImpactLabel(
  t: TFunction,
  unchanged: boolean,
  next: ApprovalCriterion | undefined,
): string {
  if (unchanged) return t("task:approvalCriteriaEvidenceKept");
  if (next) return t("task:approvalCriteriaEvidenceCleared");
  return t("task:approvalCriteriaEvidenceRemoved");
}
