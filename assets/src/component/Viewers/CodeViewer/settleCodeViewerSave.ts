type CodeViewerSaveOutcome = "saved" | "not-saved" | "cancelled" | "failed";

export async function settleCodeViewerSave(save: () => Promise<boolean>): Promise<CodeViewerSaveOutcome> {
  try {
    return (await save()) ? "saved" : "not-saved";
  } catch (error) {
    // The version conflict dialog explicitly rejects with this literal on Cancel.
    return error === "cancel" ? "cancelled" : "failed";
  }
}
