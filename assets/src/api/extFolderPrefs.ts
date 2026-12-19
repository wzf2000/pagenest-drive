import { defaultOpts, send } from "./request.ts";
import type {
  FolderBannerColor,
  FolderPresetSort,
  FolderPresetSortDir,
  FolderPresetView,
  MetadataTemplateId,
} from "../component/FileManager/folderPresetLogic.ts";

export interface UpdateFolderPreferencesPayload {
  file_id?: string;
  uri?: string;
  view?: FolderPresetView;
  sort?: FolderPresetSort;
  sort_dir?: FolderPresetSortDir;
  banner_color?: FolderBannerColor;
  banner_desc?: string;
  template?: MetadataTemplateId;
  reset?: boolean;
}

export interface UpdateFolderPreferencesResponse {
  file_id: string;
  uri: string;
  preferences: {
    view: FolderPresetView;
    sort: FolderPresetSort;
    sort_dir: FolderPresetSortDir;
    banner_color: FolderBannerColor;
    banner_desc: string;
    template: MetadataTemplateId;
  };
  metadata: Record<string, string>;
}

export interface UpdateFileMetadataTemplatePayload {
  file_id?: string;
  uri?: string;
  fields?: Record<string, string>;
  clear?: string[];
}

export interface UpdateFileMetadataTemplateResponse {
  file_id: string;
  uri: string;
  fields: Record<string, string>;
  metadata: Record<string, string>;
}

export function sendUpdateFolderPreferences(payload: UpdateFolderPreferencesPayload) {
  return send<UpdateFolderPreferencesResponse>(
    "/api/ext/v1/folders/preferences",
    {
      baseURL: "",
      method: "PUT",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendUpdateFileMetadataTemplate(payload: UpdateFileMetadataTemplatePayload) {
  return send<UpdateFileMetadataTemplateResponse>(
    "/api/ext/v1/files/metadata-template",
    {
      baseURL: "",
      method: "PUT",
      data: payload,
    },
    defaultOpts,
  );
}
