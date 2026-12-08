import { Box, FormControl, SelectChangeEvent, Typography } from "@mui/material";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { getStoragePolicyList } from "../../../../api/api";
import { StoragePolicy } from "../../../../api/dashboard";
import { useAppDispatch } from "../../../../redux/hooks";
import FacebookCircularProgress from "../../../Common/CircularProgress";
import { DenseSelect, SquareChip } from "../../../Common/StyledComponents";
import { SquareMenuItem } from "../../../FileManager/ContextMenu/ContextMenu";
export interface PolicySelectionInputProps {
  value: number;
  onChange: (value: number) => void;
  policies?: StoragePolicy[];
  loading?: boolean;
  excludedPolicyIds?: number[];
  label?: string;
}

const PolicySelectionInput = ({
  value,
  onChange,
  policies: suppliedPolicies,
  loading: suppliedLoading,
  excludedPolicyIds,
  label,
}: PolicySelectionInputProps) => {
  const { t } = useTranslation("dashboard");
  const dispatch = useAppDispatch();
  const [policies, setPolicies] = useState<StoragePolicy[]>([]);
  const [loading, setLoading] = useState(false);
  const [optionsOpen, setOptionsOpen] = useState(false);
  const [policyMap, setPolicyMap] = useState<Record<number, StoragePolicy>>({});
  // A configured pool may contain 32 selectors. Keep closed EXT selectors
  // small rather than eagerly constructing 32 copies of the full policy list.
  const visiblePolicies =
    suppliedPolicies !== undefined && !optionsOpen ? (policyMap[value] ? [policyMap[value]] : []) : policies;

  const handleChange = (event: SelectChangeEvent<unknown>) => {
    const {
      target: { value },
    } = event;
    onChange(value as number);
  };

  useEffect(() => {
    if (suppliedPolicies !== undefined) {
      setPolicies(suppliedPolicies);
      setPolicyMap(Object.fromEntries(suppliedPolicies.map((policy) => [policy.id, policy])));
      return;
    }
    setLoading(true);
    dispatch(getStoragePolicyList({ page: 1, page_size: 1000, order_by: "id", order_direction: "asc" }))
      .then((res) => {
        setPolicies(res.policies);
        setPolicyMap(
          res.policies.reduce(
            (acc, policy) => {
              acc[policy.id] = policy;
              return acc;
            },
            {} as Record<number, StoragePolicy>,
          ),
        );
      })
      .finally(() => {
        setLoading(false);
      });
  }, [suppliedPolicies]);

  return (
    <FormControl fullWidth>
      <DenseSelect
        value={value}
        required
        onChange={handleChange}
        sx={{
          minHeight: 39,
        }}
        disabled={suppliedLoading ?? loading}
        inputProps={label ? { "aria-label": label } : undefined}
        onOpen={suppliedPolicies !== undefined ? () => setOptionsOpen(true) : undefined}
        onClose={suppliedPolicies !== undefined ? () => setOptionsOpen(false) : undefined}
        MenuProps={{
          PaperProps: { sx: { maxWidth: 230 } },
          MenuListProps: {
            sx: {
              "& .MuiMenuItem-root": {
                whiteSpace: "normal",
              },
            },
          },
        }}
        renderValue={(selected: unknown) => (
          <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
            {!loading ? (
              <SquareChip
                size="small"
                key={Number(selected)}
                label={
                  policyMap[Number(selected)]?.name ?? (suppliedPolicies !== undefined ? `#${selected}` : undefined)
                }
              />
            ) : (
              <FacebookCircularProgress size={20} sx={{ mt: "1px" }} />
            )}
          </Box>
        )}
      >
        {visiblePolicies.length > 0 &&
          visiblePolicies.map((policy) => (
            <SquareMenuItem
              key={policy.id}
              value={policy.id}
              disabled={policy.id !== value && excludedPolicyIds?.includes(policy.id)}
            >
              <Box
                sx={{
                  display: "flex",
                  flexDirection: "column",
                }}
              >
                <Typography variant={"body2"} fontWeight={600}>
                  {policy.name}
                </Typography>
                <Typography variant={"caption"} color={"textSecondary"}>
                  {t(`policy.${policy.type}`)}
                </Typography>
              </Box>
            </SquareMenuItem>
          ))}
        {suppliedPolicies !== undefined && !policyMap[value] && (
          <SquareMenuItem value={value} disabled>
            #{value}
          </SquareMenuItem>
        )}
      </DenseSelect>
    </FormControl>
  );
};

export default PolicySelectionInput;
