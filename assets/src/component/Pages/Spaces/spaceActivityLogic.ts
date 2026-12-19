export const SPACE_ACTIVITY_FILTERS = [
  "all",
  "upload",
  "folder_create",
  "rename",
  "delete",
  "member_change",
  "comment",
  "space_update",
] as const;

export type SpaceActivityFilter = (typeof SPACE_ACTIVITY_FILTERS)[number];

export function formatActivityDetail(action: string, metadata?: Record<string, any> | null): string {
  if (!metadata) {
    return "";
  }
  if (action === "rename" && metadata.old_name && metadata.new_name) {
    return `${metadata.old_name} → ${metadata.new_name}`;
  }
  if (action === "member_change" && metadata.operation) {
    return metadata.role ? `${metadata.operation} · ${metadata.role}` : String(metadata.operation);
  }
  if (action === "comment" && metadata.is_reply) {
    return "reply";
  }
  return "";
}

export function activityToneColor(action: string): "primary" | "success" | "warning" | "error" | "info" | "default" {
  switch (action) {
    case "upload":
    case "folder_create":
      return "success";
    case "delete":
      return "error";
    case "rename":
    case "move":
    case "edit":
      return "warning";
    case "member_change":
    case "comment":
      return "info";
    default:
      return "default";
  }
}
