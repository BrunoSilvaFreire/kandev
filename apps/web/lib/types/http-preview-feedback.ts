/** Preview capture/feedback wire types. */
export type PreviewCaptureRect = {
  x: number;
  y: number;
  width: number;
  height: number;
  document_x?: number;
  document_y?: number;
  scroll_x?: number;
  scroll_y?: number;
  viewport_width?: number;
  viewport_height?: number;
  device_pixel_ratio?: number;
};

export type PreviewElementSnapshot = {
  tag: string;
  id?: string;
  classes: string[];
  role?: string;
  accessible_label?: string;
  visible_text?: string;
  selector?: string;
  outer_html: string;
};

export type PreviewTextEndpoint = {
  selector?: string;
  node_path: number[];
  offset: number;
};

export type PreviewTextAnchor = {
  start: PreviewTextEndpoint;
  end: PreviewTextEndpoint;
  rects?: PreviewCaptureRect[];
  union_rect?: PreviewCaptureRect;
  scroll_x?: number;
  scroll_y?: number;
  viewport_width?: number;
  viewport_height?: number;
  device_pixel_ratio?: number;
  containing_element?: PreviewElementSnapshot;
};

export type TaskPreviewScreenshot = {
  attachment_id: string;
  name: string;
  mime_type: string;
  kind: string;
  delivery_mode: string;
  size_bytes: number;
  state: string;
};

export type TaskPreviewFeedback = {
  id: string;
  task_id: string;
  kind: "text" | "element" | "screenshot";
  comment: string;
  source_kind: "browser" | "html_file";
  source_session_id?: string;
  source_label: string;
  source_path?: string;
  page_route: string;
  page_title: string;
  selected_text?: string;
  text_anchor?: PreviewTextAnchor;
  element_snapshot?: PreviewElementSnapshot;
  capture_rect?: PreviewCaptureRect;
  screenshot_attachment_id?: string;
  screenshot_attachment?: TaskPreviewScreenshot;
  version: number;
  created_at: string;
  updated_at: string;
};

export type TaskPreviewFeedbackSnapshot = {
  task_id: string;
  revision: number;
  items: TaskPreviewFeedback[];
};

export type TaskPreviewFeedbackRef = Pick<TaskPreviewFeedback, "id" | "version">;
