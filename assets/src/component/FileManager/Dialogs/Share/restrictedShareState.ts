import type { ExtShareAccess } from "../../../../api/extShare";

export interface RestrictedShareDraft {
  key: string;
  value: ExtShareAccess;
}

export const restrictedShareResourceKey = (actor?: string, fileId?: string, uri?: string, shareId?: string): string =>
  JSON.stringify([actor ?? "", fileId ?? "", uri ?? "", shareId ?? "new"]);

export const restrictedShareDraftForResource = (
  draft: RestrictedShareDraft | undefined,
  key: string,
): ExtShareAccess | undefined => (draft?.key === key ? draft.value : undefined);
