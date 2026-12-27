"use client";

import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";
import { Input } from "@kandev/ui/input";
import { IconRefresh } from "@tabler/icons-react";
import {
  hasActiveArtifactFilters,
  type ArtifactFacets,
  type ArtifactFilter,
  type ArtifactSort,
  type ArtifactStatus,
} from "@/lib/task-artifact-discovery";

const SORT_OPTIONS: ArtifactSort[] = ["updated-desc", "created-desc", "title-asc", "revision-desc"];

const SORT_KEY: Record<ArtifactSort, string> = {
  "updated-desc": "task:artifactSortUpdatedDesc",
  "created-desc": "task:artifactSortCreatedDesc",
  "title-asc": "task:artifactSortTitleAsc",
  "revision-desc": "task:artifactSortRevisionDesc",
};

const STATUS_OPTIONS: ArtifactStatus[] = ["current", "superseded", "unversioned"];

const STATUS_KEY: Record<ArtifactStatus, string> = {
  current: "task:artifactStatusCurrent",
  superseded: "task:artifactStatusSuperseded",
  unversioned: "task:artifactStatusUnversioned",
};

type Props = {
  filter: ArtifactFilter;
  onChange: (next: ArtifactFilter) => void;
  facets: ArtifactFacets;
  showType?: boolean;
  showStatus?: boolean;
  searchPlaceholder?: string;
  searchLabel?: string;
  scopeNote?: string | null;
  onRefresh?: () => void;
  refreshDisabled?: boolean;
  testIdPrefix?: string;
};

const SELECT_CLASS =
  "h-8 min-h-11 w-full cursor-pointer rounded-md border border-border bg-background px-2 text-xs md:min-h-0";

function ArtifactFilterGrid({
  filter,
  onChange,
  facets,
  showType,
  showStatus,
  testIdPrefix,
}: {
  filter: ArtifactFilter;
  onChange: (next: ArtifactFilter) => void;
  facets: ArtifactFacets;
  showType: boolean;
  showStatus: boolean;
  testIdPrefix: string;
}) {
  const { t } = useTranslation();
  return (
    <div className="grid grid-cols-2 gap-2">
      {showType && (
        <select
          value={filter.typeKey ?? ""}
          onChange={(event) =>
            onChange({ ...filter, typeKey: event.target.value === "" ? null : event.target.value })
          }
          aria-label={t("task:artifactFilterType")}
          className={SELECT_CLASS}
          data-testid={`${testIdPrefix}artifact-type-filter`}
        >
          <option value="">{t("task:artifactFilterAllTypes")}</option>
          {facets.types.map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
        </select>
      )}
      {showStatus && (
        <ArtifactStatusSelect
          status={filter.status}
          onChange={(status) => onChange({ ...filter, status })}
          testIdPrefix={testIdPrefix}
        />
      )}
      <select
        value={filter.sourceSessionId ?? ""}
        onChange={(event) =>
          onChange({
            ...filter,
            sourceSessionId: event.target.value === "" ? null : event.target.value,
          })
        }
        aria-label={t("task:artifactFilterSource")}
        className={SELECT_CLASS}
        data-testid={`${testIdPrefix}artifact-source-filter`}
      >
        <option value="">{t("task:artifactFilterAllSources")}</option>
        {facets.sources.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
        <option value="unknown">{t("task:legacySource")}</option>
      </select>
      <select
        value={filter.authorKey ?? ""}
        onChange={(event) =>
          onChange({
            ...filter,
            authorKey: event.target.value === "" ? null : event.target.value,
          })
        }
        aria-label={t("task:artifactFilterAuthor")}
        className={SELECT_CLASS}
        data-testid={`${testIdPrefix}artifact-author-filter`}
      >
        <option value="">{t("task:artifactFilterAllAuthors")}</option>
        {facets.authors.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
      <ArtifactSortSelect
        sort={filter.sort}
        onChange={(sort) => onChange({ ...filter, sort })}
        testIdPrefix={testIdPrefix}
      />
    </div>
  );
}

function ArtifactStatusSelect({
  status,
  onChange,
  testIdPrefix,
}: {
  status: ArtifactStatus | null;
  onChange: (status: ArtifactStatus | null) => void;
  testIdPrefix: string;
}) {
  const { t } = useTranslation();
  return (
    <select
      value={status ?? ""}
      onChange={(event) =>
        onChange(event.target.value === "" ? null : (event.target.value as ArtifactStatus))
      }
      aria-label={t("task:artifactFilterStatus")}
      className={SELECT_CLASS}
      data-testid={`${testIdPrefix}artifact-status-filter`}
    >
      <option value="">{t("task:artifactFilterAllStatuses")}</option>
      {STATUS_OPTIONS.map((option) => (
        <option key={option} value={option}>
          {t(STATUS_KEY[option])}
        </option>
      ))}
    </select>
  );
}

function ArtifactSortSelect({
  sort,
  onChange,
  testIdPrefix,
}: {
  sort: ArtifactSort;
  onChange: (sort: ArtifactSort) => void;
  testIdPrefix: string;
}) {
  const { t } = useTranslation();
  return (
    <select
      value={sort}
      onChange={(event) => onChange(event.target.value as ArtifactSort)}
      aria-label={t("task:artifactFilterSort")}
      className={SELECT_CLASS}
      data-testid={`${testIdPrefix}artifact-sort-select`}
    >
      {SORT_OPTIONS.map((option) => (
        <option key={option} value={option}>
          {t(SORT_KEY[option])}
        </option>
      ))}
    </select>
  );
}

function ArtifactActiveFilters({
  filter,
  onChange,
  scopeNote,
  testIdPrefix,
}: {
  filter: ArtifactFilter;
  onChange: (next: ArtifactFilter) => void;
  scopeNote: string | null;
  testIdPrefix: string;
}) {
  const { t } = useTranslation();
  const active = hasActiveArtifactFilters(filter);
  if (!active && !scopeNote) return null;
  const clearFilters = () =>
    onChange({
      ...filter,
      query: "",
      typeKey: null,
      status: null,
      sourceSessionId: null,
      authorKey: null,
    });
  return (
    <div className="flex flex-wrap items-center justify-between gap-2">
      {scopeNote && (
        <span className="text-[11px] text-muted-foreground" data-testid="artifact-scope-note">
          {scopeNote}
        </span>
      )}
      {active && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="h-7 cursor-pointer px-2 text-xs"
          onClick={clearFilters}
          data-testid={`${testIdPrefix}artifact-clear-filters`}
        >
          {t("task:artifactClearFilters")}
        </Button>
      )}
    </div>
  );
}

export function ArtifactBrowseControls({
  filter,
  onChange,
  facets,
  showType = true,
  showStatus = true,
  searchPlaceholder,
  searchLabel,
  scopeNote,
  onRefresh,
  refreshDisabled,
  testIdPrefix = "",
}: Props) {
  const { t } = useTranslation();
  return (
    <div className="space-y-2 border-b border-border/60 p-2" data-testid="artifact-browse-controls">
      <div className="flex min-w-0 items-center gap-2">
        <Input
          value={filter.query}
          onChange={(event) => onChange({ ...filter, query: event.target.value })}
          placeholder={searchPlaceholder ?? t("task:artifactSearchDocumentsPlaceholder")}
          aria-label={searchLabel ?? t("task:artifactSearchDocumentsLabel")}
          className="h-8 min-h-11 min-w-0 flex-1 text-xs md:min-h-0"
          data-testid={`${testIdPrefix}artifact-search-input`}
        />
        {onRefresh && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="min-h-11 shrink-0 cursor-pointer px-2 md:min-h-7"
            onClick={onRefresh}
            disabled={refreshDisabled}
            aria-label={t("task:refresh")}
            data-testid={`${testIdPrefix}artifact-refresh`}
          >
            <IconRefresh className="h-3.5 w-3.5" />
          </Button>
        )}
      </div>
      <ArtifactFilterGrid
        filter={filter}
        onChange={onChange}
        facets={facets}
        showType={showType}
        showStatus={showStatus}
        testIdPrefix={testIdPrefix}
      />
      <ArtifactActiveFilters
        filter={filter}
        onChange={onChange}
        scopeNote={scopeNote ?? null}
        testIdPrefix={testIdPrefix}
      />
    </div>
  );
}
