"use client";

import { useMemo, useState } from "react";
import {
  IconMessage,
  IconListCheck,
  IconGitBranch,
  IconFolder,
  IconTerminal2,
  IconGitMerge,
  IconActivity,
  IconLayoutGrid,
} from "@tabler/icons-react";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import { Badge } from "@kandev/ui/badge";
import type { Canvas } from "@/lib/api/domains/canvas-api";
import type { MobileSessionPanel } from "@/lib/state/slices/ui/types";
import type { ConnectionIssueSeverity } from "@/lib/types/connection";
import { useConnectionIssueCopy } from "@/components/app-status-bar/connection-status-item";
import { pluginRegistry, usePluginRegistry } from "@/lib/plugins/registry";
import { parsePluginPanelId } from "@/lib/state/layout-manager/plugin-panels";
import { PluginPanelPicker } from "./plugin-panel-picker";
import { registrationIsVisible } from "../plugin-task-panel";
import { useOptionalPortForwardingVisibility } from "../port-forwarding-visibility-provider";
import { useFeature } from "@/hooks/domains/features/use-feature";

type SessionMobileBottomNavProps = {
  activePanel: MobileSessionPanel;
  onPanelChange: (panel: MobileSessionPanel) => void;
  showUsage?: boolean;
  showDocuments?: boolean;
  showTaskHistory?: boolean;
  showCompletionRequirements?: boolean;
  planBadge?: boolean;
  changesBadge?: number;
  hasReview?: boolean;
  showStatus: boolean;
  onOpenStatus: () => void;
  connectionIssueSeverity?: ConnectionIssueSeverity;
  taskCanvases?: Canvas[];
  onOpenCanvas?: (canvasId: string) => void;
  taskId?: string | null;
  sessionId?: string | null;
  sessionKind?: "managed" | "passthrough" | null;
};

type NavItem = {
  label: string;
  testId?: string;
  icon: React.ReactNode;
  badge?: React.ReactNode;
  active?: boolean;
  connectionIssueSeverity?: Exclude<ConnectionIssueSeverity, "none">;
} & ({ panel: MobileSessionPanel; onClick?: never } | { panel?: never; onClick: () => void });

function hasMobilePluginPanels(
  taskId: string | null,
  sessionId: string | null,
  sessionKind: "managed" | "passthrough" | null,
): boolean {
  if (!taskId) return false;
  return pluginRegistry.getTaskPanels().some(
    (registration) =>
      registration.mobileEnabled &&
      registrationIsVisible(registration, {
        taskId,
        sessionId,
        sessionKind,
        presentation: "mobile",
      }),
  );
}

function isMorePanelActive(activePanel: MobileSessionPanel): boolean {
  return (
    parsePluginPanelId(activePanel) !== undefined ||
    activePanel === "usage" ||
    activePanel === "documents" ||
    activePanel === "task-history" ||
    activePanel === "completion-requirements" ||
    activePanel === "background-work"
  );
}

function panelsNavItem(
  activePanel: MobileSessionPanel,
  onOpenPluginPicker: () => void,
  t: (key: string) => string,
): NavItem {
  return {
    label: t("common:panels"),
    icon: <IconLayoutGrid className="h-5 w-5" />,
    active: isMorePanelActive(activePanel),
    onClick: onOpenPluginPicker,
  };
}

/** The fixed conversation deck: chat, plan, changes, files, review, terminal. */
function coreNavItems({
  planBadge,
  changesBadge,
  hasReview,
  t,
}: {
  planBadge: boolean;
  changesBadge: number;
  hasReview: boolean;
  t: (key: string) => string;
}): NavItem[] {
  return [
    { panel: "chat", label: t("task:chat"), icon: <IconMessage className="h-5 w-5" /> },
    {
      panel: "plan",
      label: t("task:plan"),
      icon: <IconListCheck className="h-5 w-5" />,
      badge: planBadge ? (
        <span className="absolute -top-0.5 -right-0.5 h-2 w-2 rounded-full bg-amber-500" />
      ) : undefined,
    },
    {
      panel: "changes",
      label: t("task:changes"),
      icon: <IconGitBranch className="h-5 w-5" />,
      badge:
        changesBadge > 0 ? (
          <Badge
            variant="secondary"
            className="absolute -top-1 -right-2 h-4 min-w-4 px-1 text-[10px]"
          >
            {changesBadge > 99 ? "99+" : changesBadge}
          </Badge>
        ) : undefined,
    },
    { panel: "files", label: t("task:files"), icon: <IconFolder className="h-5 w-5" /> },
    ...(hasReview
      ? [
          {
            panel: "review" as const,
            label: t("task:review"),
            icon: <IconGitMerge className="h-5 w-5" />,
          },
        ]
      : []),
    {
      panel: "terminal",
      label: t("task:terminal"),
      icon: <IconTerminal2 className="h-5 w-5" />,
    },
  ];
}

function buildMobileNavItems({
  activePanel,
  planBadge,
  changesBadge,
  hasReview,
  showStatus,
  onOpenStatus,
  onOpenPluginPicker,
  showUsage,
  showDocuments,
  showTaskHistory,
  showCompletionRequirements,
  hasTaskCanvases,
  hasPortForwarding,
  hasBackgroundWork,
  mobilePluginPanelsAvailable,
  connectionIssueSeverity,
  t,
}: {
  activePanel: MobileSessionPanel;
  planBadge: boolean;
  changesBadge: number;
  hasReview: boolean;
  showStatus: boolean;
  onOpenStatus: () => void;
  onOpenPluginPicker: () => void;
  showUsage: boolean;
  showDocuments: boolean;
  showTaskHistory: boolean;
  showCompletionRequirements: boolean;
  hasTaskCanvases: boolean;
  hasPortForwarding: boolean;
  hasBackgroundWork: boolean;
  connectionIssueSeverity: ConnectionIssueSeverity;
  t: (key: string) => string;
  mobilePluginPanelsAvailable: boolean;
}): NavItem[] {
  return [
    ...coreNavItems({ planBadge, changesBadge, hasReview, t }),
    ...buildTrailingNavItems({
      activePanel,
      onOpenPluginPicker,
      showStatus,
      onOpenStatus,
      connectionIssueSeverity,
      showUsage,
      showDocuments,
      showTaskHistory,
      showCompletionRequirements,
      hasTaskCanvases,
      hasPortForwarding,
      hasBackgroundWork,
      mobilePluginPanelsAvailable,
      t,
    }),
  ];
}

/** Panels and status entries, kept separate so the core deck stays readable. */
function buildTrailingNavItems(input: {
  activePanel: MobileSessionPanel;
  onOpenPluginPicker: () => void;
  showStatus: boolean;
  onOpenStatus: () => void;
  connectionIssueSeverity: ConnectionIssueSeverity;
  showUsage: boolean;
  showDocuments: boolean;
  showTaskHistory: boolean;
  showCompletionRequirements: boolean;
  hasTaskCanvases: boolean;
  hasPortForwarding: boolean;
  hasBackgroundWork: boolean;
  mobilePluginPanelsAvailable: boolean;
  t: (key: string) => string;
}): NavItem[] {
  const showsPanels =
    input.showUsage ||
    input.showDocuments ||
    input.showTaskHistory ||
    input.showCompletionRequirements ||
    input.hasTaskCanvases ||
    input.hasPortForwarding ||
    input.hasBackgroundWork ||
    input.mobilePluginPanelsAvailable;
  return [
    ...(showsPanels ? [panelsNavItem(input.activePanel, input.onOpenPluginPicker, input.t)] : []),
    ...(input.showStatus
      ? [
          {
            label: input.t("task:status"),
            icon: <IconActivity className="h-5 w-5" />,
            onClick: input.onOpenStatus,
            ...(input.connectionIssueSeverity !== "none" && {
              connectionIssueSeverity: input.connectionIssueSeverity,
            }),
          },
        ]
      : []),
  ];
}

/** Builds the nav deck from the memoised input, keeping the shell component thin. */
function useMobileNavItems(
  input: {
    activePanel: MobileSessionPanel;
    planBadge: boolean;
    changesBadge: number;
    hasReview: boolean;
    showStatus: boolean;
    onOpenStatus: () => void;
    showUsage: boolean;
    showDocuments: boolean;
    showTaskHistory: boolean;
    showCompletionRequirements: boolean;
    taskCanvasesLength: number;
    hasPortForwarding: boolean;
    hasBackgroundWork: boolean;
    mobilePluginPanelsAvailable: boolean;
    connectionIssueSeverity: ConnectionIssueSeverity;
    registryVersion: number;
    t: (key: string) => string;
  },
  onOpenPluginPicker: () => void,
): NavItem[] {
  return useMemo(
    () =>
      buildMobileNavItems({
        activePanel: input.activePanel,
        planBadge: input.planBadge,
        changesBadge: input.changesBadge,
        hasReview: input.hasReview,
        showStatus: input.showStatus,
        onOpenStatus: input.onOpenStatus,
        onOpenPluginPicker,
        showUsage: input.showUsage,
        showDocuments: input.showDocuments,
        showTaskHistory: input.showTaskHistory,
        showCompletionRequirements: input.showCompletionRequirements,
        hasTaskCanvases: input.taskCanvasesLength > 0,
        hasPortForwarding: input.hasPortForwarding,
        hasBackgroundWork: input.hasBackgroundWork,
        mobilePluginPanelsAvailable: input.mobilePluginPanelsAvailable,
        connectionIssueSeverity: input.connectionIssueSeverity,
        t: input.t,
      }),
    // registryVersion re-renders the deck when plugin panel registrations change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [input, onOpenPluginPicker, input.registryVersion],
  );
}

/** Runtime capability flags that decide whether extra nav entries exist. */
function useMobileNavCapabilities({
  taskId,
  sessionId,
  sessionKind,
}: {
  taskId: string | null;
  sessionId: string | null;
  sessionKind: SessionMobileBottomNavProps["sessionKind"];
}) {
  const portForwarding = useOptionalPortForwardingVisibility();
  const backgroundWorkEnabled = useFeature("agentBackgroundWork");
  return {
    hasPortForwarding: Boolean(taskId && portForwarding),
    hasBackgroundWork: Boolean(
      taskId && sessionId && sessionKind === "managed" && backgroundWorkEnabled,
    ),
  };
}

export function SessionMobileBottomNav({
  activePanel,
  onPanelChange,
  showUsage = false,
  showDocuments = false,
  showTaskHistory = false,
  showCompletionRequirements = false,
  planBadge = false,
  changesBadge = 0,
  hasReview = false,
  showStatus,
  onOpenStatus,
  connectionIssueSeverity = "none",
  taskCanvases = [],
  onOpenCanvas,
  taskId = null,
  sessionId = null,
  sessionKind = null,
}: SessionMobileBottomNavProps) {
  const { t } = useTranslation();
  const { hasPortForwarding, hasBackgroundWork } = useMobileNavCapabilities({
    taskId,
    sessionId,
    sessionKind,
  });
  usePluginRegistry();
  const registryVersion = pluginRegistry.getVersion();
  const [pluginPickerOpen, setPluginPickerOpen] = useState(false);
  const mobilePluginPanelsAvailable = hasMobilePluginPanels(taskId, sessionId, sessionKind);
  const navInput = useMemo(
    () => ({
      activePanel,
      planBadge,
      changesBadge,
      hasReview,
      showStatus,
      onOpenStatus,
      showUsage,
      showDocuments,
      showTaskHistory,
      showCompletionRequirements,
      taskCanvasesLength: taskCanvases.length,
      hasPortForwarding,
      hasBackgroundWork,
      mobilePluginPanelsAvailable,
      connectionIssueSeverity,
      registryVersion,
      t,
    }),
    [
      activePanel,
      planBadge,
      changesBadge,
      hasReview,
      showStatus,
      onOpenStatus,
      showUsage,
      showDocuments,
      showTaskHistory,
      showCompletionRequirements,
      taskCanvases.length,
      hasPortForwarding,
      hasBackgroundWork,
      mobilePluginPanelsAvailable,
      connectionIssueSeverity,
      registryVersion,
      t,
    ],
  );
  const items = useMobileNavItems(navInput, () => setPluginPickerOpen(true));

  return (
    <nav
      className="fixed bottom-0 left-0 right-0 z-40 flex items-center overflow-x-auto overscroll-x-contain border-t border-border bg-background"
      data-testid="session-mobile-bottom-nav"
      style={{ paddingBottom: "env(safe-area-inset-bottom, 0px)" }}
    >
      <MobileNavDeck
        items={items}
        activePanel={activePanel}
        onPanelChange={onPanelChange}
        pickerOpen={pluginPickerOpen}
        onPickerOpenChange={setPluginPickerOpen}
        picker={{
          showUsage,
          showDocuments,
          showTaskHistory,
          showCompletionRequirements,
          taskCanvases,
          onOpenCanvas,
          taskId,
          sessionId,
          sessionKind,
          backgroundWorkAvailable: hasBackgroundWork,
        }}
      />
    </nav>
  );
}

function MobileNavButton({
  item,
  activePanel,
  onPanelChange,
}: {
  item: NavItem;
  activePanel: MobileSessionPanel;
  onPanelChange: (panel: MobileSessionPanel) => void;
}) {
  const issueDetails = useConnectionIssueCopy(item.connectionIssueSeverity ?? "none");

  return (
    <button
      type="button"
      onClick={item.onClick ?? (() => onPanelChange(item.panel))}
      className={cn(
        "flex min-h-11 min-w-11 flex-1 shrink-0 cursor-pointer flex-col items-center justify-center gap-0.5 px-2 py-2 transition-colors",
        mobileNavColorClass(item, activePanel, issueDetails !== null),
      )}
      aria-label={issueDetails?.description}
      onFocus={(event) =>
        event.currentTarget.scrollIntoView?.({ block: "nearest", inline: "nearest" })
      }
      data-testid={item.panel === "changes" ? "mobile-session-nav-changes" : item.testId}
      data-connection-severity={item.connectionIssueSeverity}
    >
      <span className="relative">
        {item.icon}
        {item.badge}
        {issueDetails && (
          <span
            className={cn(
              "absolute -right-1 -top-1 size-2 rounded-full ring-2 ring-background",
              issueDetails.dotClass,
            )}
            aria-hidden="true"
          />
        )}
      </span>
      <span className="text-[10px] font-medium truncate">{item.label}</span>
    </button>
  );
}

function mobileNavColorClass(
  item: NavItem,
  activePanel: MobileSessionPanel,
  hasConnectionIssue: boolean,
) {
  if (hasConnectionIssue) {
    return item.connectionIssueSeverity === "lost" ? "text-destructive" : "text-amber-500";
  }
  return activePanel === item.panel || item.active === true
    ? "text-primary"
    : "text-muted-foreground hover:text-foreground";
}

/** Deck buttons plus the plugin picker, split out of the shell component. */
function MobileNavDeck({
  items,
  activePanel,
  onPanelChange,
  pickerOpen,
  onPickerOpenChange,
  picker,
}: {
  items: NavItem[];
  activePanel: MobileSessionPanel;
  onPanelChange: (panel: MobileSessionPanel) => void;
  pickerOpen: boolean;
  onPickerOpenChange: (open: boolean) => void;
  picker: Omit<
    React.ComponentProps<typeof PluginPanelPicker>,
    "open" | "onOpenChange" | "onSelect"
  >;
}) {
  return (
    <>
      {items.map((item) => (
        <MobileNavButton
          key={item.panel ?? item.label}
          item={item}
          activePanel={activePanel}
          onPanelChange={onPanelChange}
        />
      ))}
      <PluginPanelPicker
        {...picker}
        open={pickerOpen}
        onOpenChange={onPickerOpenChange}
        onSelect={onPanelChange}
      />
    </>
  );
}
