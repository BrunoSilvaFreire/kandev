import { describe, expect, it } from "vitest";
import { buildExtraPanelActions } from "./dockview-extra-panel-actions";
import { makeApi, makeStore } from "./dockview-panel-actions.test-utils";
import { COMPLETION_REQUIREMENTS_PANEL_ID } from "./layout-manager";

describe("addCompletionRequirementsPanel", () => {
  it("adds the registered completion requirements panel in the center group", () => {
    const api = makeApi();
    const store = makeStore(api);
    const actions = buildExtraPanelActions(store.set, store.get);

    actions.addCompletionRequirementsPanel({ inCenter: true });

    expect(api.getPanel(COMPLETION_REQUIREMENTS_PANEL_ID)).toMatchObject({
      id: COMPLETION_REQUIREMENTS_PANEL_ID,
      api: { component: COMPLETION_REQUIREMENTS_PANEL_ID },
    });
  });
});
