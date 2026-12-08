import { WeightedStoragePolicy } from "../../../../api/dashboard";

export const maxWeightedPolicies = 32;
export const maxPolicyWeight = 1_000_000;

// Shape validation is mirrored for immediate form feedback. Existence,
// authorization and driver suitability remain server-side decisions.
export const validateWeightedStoragePolicies = (
  pool: WeightedStoragePolicy[],
): "size" | "policy" | "weight" | "positive" | undefined => {
  if (!pool.length) return undefined;
  if (pool.length > maxWeightedPolicies) return "size";
  const ids = new Set<number>();
  for (const entry of pool) {
    if (!Number.isSafeInteger(entry.policy_id) || entry.policy_id <= 0 || ids.has(entry.policy_id)) return "policy";
    if (!Number.isInteger(entry.weight) || entry.weight < 0 || entry.weight > maxPolicyWeight) return "weight";
    ids.add(entry.policy_id);
  }
  return pool.some((entry) => entry.weight > 0) ? undefined : "positive";
};
