import { AppError, defaultOpts, getAccessToken, Response, send } from "./request.ts";

export interface VaultDTO {
  id: string;
  name: string;
  kdf_algo: string;
  kdf_iterations: number;
  kdf_salt: string;
  wrapped_key_password: string;
  wrapped_key_recovery: string;
  key_verifier: string;
  auto_lock_minutes: number;
  used_bytes: number;
  quota_bytes: number;
  item_count: number;
  file_count: number;
  folder_count: number;
  created_at: number;
  updated_at: number;
}

export interface VaultStatusResponse {
  exists: boolean;
  vault?: VaultDTO;
}

export interface CreateVaultInput {
  name?: string;
  kdf_algo: string;
  kdf_iterations: number;
  kdf_salt: string;
  wrapped_key_password: string;
  wrapped_key_recovery: string;
  key_verifier: string;
  auto_lock_minutes?: number;
}

export interface UpdateVaultKeysInput {
  name?: string;
  kdf_algo?: string;
  kdf_iterations?: number;
  kdf_salt?: string;
  wrapped_key_password?: string;
  wrapped_key_recovery?: string;
  key_verifier?: string;
  auto_lock_minutes?: number;
}

export interface DeleteVaultResponse {
  destroyed: boolean;
  removed_blobs: number;
  freed_bytes: number;
}

export interface VaultItemDTO {
  id: string;
  vault_id: string;
  parent_id: string;
  is_folder: boolean;
  encrypted_meta: string;
  cipher_size: number;
  created_at: number;
  updated_at: number;
}

export interface VaultItemsResponse {
  vault_id: string;
  parent_id: string;
  used_bytes: number;
  quota_bytes: number;
  items: VaultItemDTO[];
}

export interface DeleteVaultItemResponse {
  deleted_count: number;
  freed_bytes: number;
}

export function sendGetVault() {
  return send<VaultStatusResponse>(
    "/api/ext/v1/vault",
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendCreateVault(input: CreateVaultInput) {
  return send<VaultStatusResponse>(
    "/api/ext/v1/vault",
    {
      baseURL: "",
      method: "POST",
      data: input,
    },
    defaultOpts,
  );
}

export function sendUpdateVaultKeys(input: UpdateVaultKeysInput) {
  return send<VaultStatusResponse>(
    "/api/ext/v1/vault/keys",
    {
      baseURL: "",
      method: "PATCH",
      data: input,
    },
    defaultOpts,
  );
}

export function sendDeleteVault() {
  return send<DeleteVaultResponse>(
    "/api/ext/v1/vault?confirm=true",
    {
      baseURL: "",
      method: "DELETE",
      data: { confirm: true },
    },
    defaultOpts,
  );
}

export function sendListVaultItems(parentId = "") {
  return send<VaultItemsResponse>(
    "/api/ext/v1/vault/items",
    {
      baseURL: "",
      method: "GET",
      params: parentId ? { parent_id: parentId } : undefined,
    },
    defaultOpts,
  );
}

export function sendCreateVaultFolder(parentId: string, encryptedMeta: string) {
  return send<VaultItemDTO>(
    "/api/ext/v1/vault/folders",
    {
      baseURL: "",
      method: "POST",
      data: {
        parent_id: parentId || "",
        encrypted_meta: encryptedMeta,
      },
    },
    defaultOpts,
  );
}

export function sendUploadVaultItem(
  parentId: string,
  encryptedMeta: string,
  encryptedBlob: Blob,
  onProgress?: (loaded: number, total?: number) => void,
) {
  const formData = new FormData();
  formData.append("parent_id", parentId || "");
  formData.append("encrypted_meta", encryptedMeta);
  // Strictly opaque filename in multipart header: never transmit plaintext filenames.
  formData.append("file", encryptedBlob, "encrypted.pnv");
  return send<VaultItemDTO>(
    "/api/ext/v1/vault/items",
    {
      baseURL: "",
      method: "POST",
      data: formData,
      onUploadProgress: onProgress
        ? (evt) => {
            onProgress(evt.loaded, evt.total);
          }
        : undefined,
    },
    defaultOpts,
  );
}

export function fetchVaultItemBlob(itemId: string) {
  return async (dispatch: any): Promise<Blob> => {
    const authToken = await dispatch(getAccessToken());
    const resp = await fetch(`/api/ext/v1/vault/items/${encodeURIComponent(itemId)}/blob`, {
      method: "GET",
      credentials: "same-origin",
      headers: authToken ? { Authorization: authToken } : undefined,
    });
    const contentType = resp.headers.get("content-type") || "";
    if (!resp.ok) {
      throw new Error(`Failed to fetch encrypted blob (${resp.status})`);
    }
    if (contentType.includes("application/json")) {
      const payload = (await resp.json()) as Response<unknown>;
      throw new AppError(payload);
    }
    return await resp.blob();
  };
}

export function sendUpdateVaultItem(
  itemId: string,
  input: { parent_id?: string; encrypted_meta?: string },
) {
  return send<VaultItemDTO>(
    `/api/ext/v1/vault/items/${encodeURIComponent(itemId)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: input,
    },
    defaultOpts,
  );
}

export function sendDeleteVaultItem(itemId: string) {
  return send<DeleteVaultItemResponse>(
    `/api/ext/v1/vault/items/${encodeURIComponent(itemId)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}
