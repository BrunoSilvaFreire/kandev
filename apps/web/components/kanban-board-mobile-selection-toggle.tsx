"use client";

/** Mobile-only task-selection toggle, split out to keep kanban-board lean. */
import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";

export function MobileSelectionToggle({ active, onToggle }: { active: boolean; onToggle: () => void }) {
  const { t } = useTranslation();
  return (
    <div className="px-2 py-1">
      <Button
        variant="outline"
        className="cursor-pointer"
        aria-pressed={active}
        onClick={onToggle}
        data-testid="mobile-select-tasks"
      >
        {t(active ? "kanban:cancelTaskSelection" : "kanban:selectTasks")}
      </Button>
    </div>
  );
}
