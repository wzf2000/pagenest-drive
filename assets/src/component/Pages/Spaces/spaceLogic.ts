export type SpaceRoleType = "viewer" | "editor" | "manager";

export interface SpaceMemberLike {
  user_id: string;
  role: SpaceRoleType | string;
}

export function spaceRoleRank(role?: string | null): number {
  switch (role) {
    case "viewer":
      return 1;
    case "editor":
      return 2;
    case "manager":
      return 3;
    default:
      return 0;
  }
}

export function canBrowseSpace(role?: string | null): boolean {
  return spaceRoleRank(role) >= 1;
}

export function canEditSpaceFiles(role?: string | null, archived = false): boolean {
  if (archived) {
    return false;
  }
  return spaceRoleRank(role) >= 2;
}

export function canManageSpace(role?: string | null): boolean {
  return spaceRoleRank(role) >= 3;
}

export function countSpaceManagers(members: SpaceMemberLike[]): number {
  return members.reduce((acc, m) => (m.role === "manager" ? acc + 1 : acc), 0);
}

export function canRemoveOrDemoteSpaceMember(
  members: SpaceMemberLike[],
  targetUserId: string,
  nextRole?: SpaceRoleType,
): boolean {
  const target = members.find((m) => m.user_id === targetUserId);
  if (!target) {
    return false;
  }
  if (target.role !== "manager") {
    return true;
  }
  if (nextRole === "manager") {
    return true;
  }
  return countSpaceManagers(members) > 1;
}

export function normalizeSpaceSlugDraft(name: string): string {
  const clean = name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48);
  return clean;
}

export function buildSpaceQuotaPercent(usedBytes: number, quotaBytes: number): number {
  if (!quotaBytes || quotaBytes <= 0) {
    return 0;
  }
  const pct = (Math.max(0, usedBytes) / quotaBytes) * 100;
  return Math.min(100, Math.round(pct * 10) / 10);
}

export const SPACE_ACCENT_COLORS = [
  "#355848", // Forest Green (PageNest Primary)
  "#4B7562", // Pine Sage
  "#7A6348", // Warm Umber
  "#34627A", // Deep Slate Blue
  "#8C4A3E", // Terracotta Ink
  "#5D536B", // Editorial Plum
];
