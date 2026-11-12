"use client";

import { useTranslation } from "react-i18next";
import { IconAdjustmentsHorizontal, IconX } from "@tabler/icons-react";
import { Button } from "@kandev/ui/button";
import { Input } from "@kandev/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kandev/ui/select";
import { ToggleGroup, ToggleGroupItem } from "@kandev/ui/toggle-group";
import { Sheet, SheetContent, SheetHeader, SheetTitle, SheetTrigger } from "@kandev/ui/sheet";
import { Badge } from "@kandev/ui/badge";
import { useResponsiveBreakpoint } from "@/hooks/use-responsive-breakpoint";
import {
  isTriageViewDefault,
  type TriageAge,
  type TriageGroupBy,
  type TriageKind,
  type TriageSort,
  type TriageView,
} from "@/lib/needs-you-inbox/triage-view";

const AGE_OPTIONS: { value: TriageAge; labelKey: string }[] = [
  { value: "all", labelKey: "needsYouInbox:triageAgeAll" },
  { value: "1h", labelKey: "needsYouInbox:triageAge1h" },
  { value: "24h", labelKey: "needsYouInbox:triageAge24h" },
  { value: "7d", labelKey: "needsYouInbox:triageAge7d" },
];

const SORT_OPTIONS: { value: TriageSort; labelKey: string }[] = [
  { value: "newest", labelKey: "needsYouInbox:triageSortNewest" },
  { value: "oldest", labelKey: "needsYouInbox:triageSortOldest" },
  { value: "task", labelKey: "needsYouInbox:triageSortTask" },
];

const TRIAGE_SORT_OPTIONS: { value: TriageSort; labelKey: string }[] = [
  { value: "priority", labelKey: "needsYouInbox:triageSortPriority" },
  ...SORT_OPTIONS,
];

const GROUP_OPTIONS: { value: TriageGroupBy; labelKey: string }[] = [
  { value: "none", labelKey: "needsYouInbox:triageGroupNone" },
  { value: "task", labelKey: "needsYouInbox:triageGroupTask" },
  { value: "kind", labelKey: "needsYouInbox:triageGroupKind" },
  { value: "day", labelKey: "needsYouInbox:triageGroupDay" },
];

export type TriageToolbarProps = {
  view: TriageView;
  onChange: (view: TriageView) => void;
  tasks: { id: string; title: string }[];
  sessionStates: string[];
  limited: boolean;
  scope?: "needs-you" | "triage" | "failed" | "history";
};

function LabelledSelect<T extends string>({
  labelKey,
  value,
  options,
  onChange,
  testId,
}: {
  labelKey: string;
  value: T;
  options: { value: T; labelKey: string }[];
  onChange: (value: T) => void;
  testId: string;
}) {
  const { t } = useTranslation();
  return (
    <Select value={value} onValueChange={(next) => onChange(next as T)}>
      <SelectTrigger
        className="h-8 w-full cursor-pointer max-md:min-h-11 sm:w-40 [@media(pointer:coarse)]:min-h-11"
        aria-label={t(labelKey)}
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {options.map((option) => (
          <SelectItem
            key={option.value}
            value={option.value}
            className="cursor-pointer"
            data-testid={`${testId}-${option.value}`}
          >
            {t(option.labelKey)}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function KindToggle({ view, onChange }: Pick<TriageToolbarProps, "view" | "onChange">) {
  const { t } = useTranslation();
  return (
    <ToggleGroup
      type="multiple"
      value={view.kinds}
      onValueChange={(kinds) => onChange({ ...view, kinds: kinds as TriageKind[] })}
      className="justify-start"
      aria-label={t("needsYouInbox:triageKindFilter")}
    >
      <ToggleGroupItem
        value="question"
        className="cursor-pointer max-md:min-h-11 [@media(pointer:coarse)]:min-h-11"
        data-testid="needs-you-triage-kind-question"
      >
        {t("needsYouInbox:triageKindQuestion")}
      </ToggleGroupItem>
      <ToggleGroupItem
        value="approval"
        className="cursor-pointer max-md:min-h-11 [@media(pointer:coarse)]:min-h-11"
        data-testid="needs-you-triage-kind-approval"
      >
        {t("needsYouInbox:triageKindApproval")}
      </ToggleGroupItem>
    </ToggleGroup>
  );
}

function TaskAndStateFilters({
  view,
  onChange,
  tasks,
  sessionStates,
}: Pick<TriageToolbarProps, "view" | "onChange" | "tasks" | "sessionStates">) {
  const { t } = useTranslation();
  const stateValue = view.sessionStates[0] ?? "all";
  return (
    <>
      <Select
        value={view.taskId ?? "all"}
        onValueChange={(next) => onChange({ ...view, taskId: next === "all" ? null : next })}
      >
        <SelectTrigger
          className="h-8 w-full cursor-pointer max-md:min-h-11 sm:w-48 [@media(pointer:coarse)]:min-h-11"
          aria-label={t("needsYouInbox:triageTaskFilter")}
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem
            value="all"
            className="cursor-pointer"
            data-testid="needs-you-triage-task-all"
          >
            {t("needsYouInbox:triageTaskAll")}
          </SelectItem>
          {tasks.map((task) => (
            <SelectItem key={task.id} value={task.id} className="cursor-pointer">
              {task.title}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {sessionStates.length > 0 && (
        <Select
          value={stateValue}
          onValueChange={(next) =>
            onChange({ ...view, sessionStates: next === "all" ? [] : [next] })
          }
        >
          <SelectTrigger
            className="h-8 w-full cursor-pointer max-md:min-h-11 sm:w-44 [@media(pointer:coarse)]:min-h-11"
            aria-label={t("needsYouInbox:triageStateFilter")}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all" className="cursor-pointer">
              {t("needsYouInbox:triageStateAll")}
            </SelectItem>
            {sessionStates.map((state) => (
              <SelectItem key={state} value={state} className="cursor-pointer">
                {state}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )}
    </>
  );
}

function TriageFilterControls(props: TriageToolbarProps) {
  const { t } = useTranslation();
  const { view, onChange } = props;
  let searchLabelKey = "needsYouInbox:triageSearchPlaceholder";
  if (props.scope === "history") searchLabelKey = "inboxHistory:searchLoadedPlaceholder";
  else if (props.scope === "failed") searchLabelKey = "failedInbox:searchLoadedPlaceholder";
  return (
    <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center">
      <Input
        value={view.query}
        onChange={(event) => onChange({ ...view, query: event.target.value })}
        placeholder={t(searchLabelKey)}
        aria-label={t(searchLabelKey)}
        className="h-8 w-full sm:w-56 max-md:min-h-11 [@media(pointer:coarse)]:min-h-11"
        data-testid="needs-you-triage-search"
      />
      {props.scope === "needs-you" && <KindToggle view={view} onChange={onChange} />}
      {(props.scope === "needs-you" || props.tasks.length > 0) && (
        <TaskAndStateFilters {...props} />
      )}
      <LabelledSelect
        labelKey="needsYouInbox:triageAgeFilter"
        value={view.age}
        options={AGE_OPTIONS}
        onChange={(age) => onChange({ ...view, age })}
        testId="needs-you-triage-age"
      />
      <LabelledSelect
        labelKey="needsYouInbox:triageSortFilter"
        value={view.sort}
        options={props.scope === "triage" ? TRIAGE_SORT_OPTIONS : SORT_OPTIONS}
        onChange={(sort) => onChange({ ...view, sort })}
        testId="needs-you-triage-sort"
      />
      <LabelledSelect
        labelKey="needsYouInbox:triageGroupFilter"
        value={view.groupBy}
        options={
          props.scope === "failed"
            ? GROUP_OPTIONS.filter((option) => option.value !== "kind")
            : GROUP_OPTIONS
        }
        onChange={(groupBy) => onChange({ ...view, groupBy })}
        testId="needs-you-triage-group"
      />
      {!isTriageViewDefault(view, props.scope) && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="cursor-pointer"
          onClick={() => onChange({ ...view, ...defaultViewOverrides() })}
          data-testid="needs-you-triage-clear"
        >
          <IconX className="mr-1 h-4 w-4" />
          {t("needsYouInbox:triageClear")}
        </Button>
      )}
    </div>
  );
}

// Only the filter fields are cleared; sort and grouping are view preferences
// the operator keeps across a filter reset.
function defaultViewOverrides() {
  return {
    kinds: ["question", "approval"] as TriageKind[],
    taskId: null,
    sessionStates: [],
    age: "all" as TriageAge,
    query: "",
  };
}

function LimitedNotice({ limited }: { limited: boolean }) {
  const { t } = useTranslation();
  if (!limited) return null;
  return (
    <p className="text-xs text-muted-foreground" data-testid="needs-you-inbox-truncated">
      {t("needsYouInbox:triageLimitedToNewest")}
    </p>
  );
}

function LoadedHistoryNotice() {
  const { t } = useTranslation();
  return <p className="text-xs text-muted-foreground">{t("inboxHistory:loadedPageScope")}</p>;
}

function LoadedPageNotice({ scope }: { scope?: TriageToolbarProps["scope"] }) {
  const { t } = useTranslation();
  if (scope === "history") return <LoadedHistoryNotice />;
  if (scope !== "failed") return null;
  return <p className="text-xs text-muted-foreground">{t("failedInbox:loadedPageScope")}</p>;
}

// Desktop renders the controls inline; a phone-sized or coarse-pointer viewport
// collapses them behind a sheet so the list keeps the full height.
export function TriageToolbar(props: TriageToolbarProps) {
  const { t } = useTranslation();
  const { usesDesktopWorkbench } = useResponsiveBreakpoint();

  if (usesDesktopWorkbench) {
    return (
      <div className="space-y-2" data-testid="needs-you-triage-toolbar">
        <div className="flex items-center gap-2" data-testid="inbox-filter-header">
          <IconAdjustmentsHorizontal className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
          <TriageFilterControls {...props} />
        </div>
        <LimitedNotice limited={props.limited} />
        <LoadedPageNotice scope={props.scope} />
      </div>
    );
  }

  return (
    <div className="space-y-2" data-testid="needs-you-triage-toolbar">
      <div className="flex items-center justify-between gap-2" data-testid="inbox-filter-header">
        <Sheet>
          <SheetTrigger asChild>
            <Button
              type="button"
              variant="outline"
              className="cursor-pointer max-md:min-h-11 [@media(pointer:coarse)]:min-h-11"
              data-testid="needs-you-triage-filters-open"
            >
              <IconAdjustmentsHorizontal className="mr-1 h-4 w-4" />
              {t("needsYouInbox:triageFilters")}
            </Button>
          </SheetTrigger>
          <SheetContent side="bottom" className="max-h-[85vh] overflow-y-auto">
            <SheetHeader>
              <SheetTitle>{t("needsYouInbox:triageFilters")}</SheetTitle>
            </SheetHeader>
            <div className="px-4 pb-6">
              <TriageFilterControls {...props} />
            </div>
          </SheetContent>
        </Sheet>
        {!isTriageViewDefault(props.view, props.scope) && (
          <Badge variant="secondary" data-testid="needs-you-triage-active-filters">
            {t("needsYouInbox:triageFiltersActive")}
          </Badge>
        )}
      </div>
      <LimitedNotice limited={props.limited} />
      <LoadedPageNotice scope={props.scope} />
    </div>
  );
}
