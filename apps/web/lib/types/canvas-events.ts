// Canvas lifecycle WS events. Split out of backend.ts to keep that file under
// the 600-line limit; folded back into BackendMessageMap by intersection.

import type { BackendMessage } from "./backend-message";
import type { CanvasLifecyclePayload } from "./backend";

export type CanvasBackendMessageMap = {
  "canvas.created": BackendMessage<"canvas.created", CanvasLifecyclePayload>;
  "canvas.updated": BackendMessage<"canvas.updated", CanvasLifecyclePayload>;
  "canvas.release.activated": BackendMessage<"canvas.release.activated", CanvasLifecyclePayload>;
  "canvas.release.permission_required": BackendMessage<
    "canvas.release.permission_required",
    CanvasLifecyclePayload
  >;
  "canvas.promoted": BackendMessage<"canvas.promoted", CanvasLifecyclePayload>;
  "canvas.archived": BackendMessage<"canvas.archived", CanvasLifecyclePayload>;
  "canvas.restored": BackendMessage<"canvas.restored", CanvasLifecyclePayload>;
  "canvas.removed": BackendMessage<"canvas.removed", CanvasLifecyclePayload>;
};
