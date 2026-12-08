import { Button, Collapse, FormControlLabel, IconButton, Stack, Switch, Tooltip } from "@mui/material";
import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getStoragePolicyList } from "../../../../api/api";
import { StoragePolicy, WeightedStoragePolicy } from "../../../../api/dashboard";
import { useAppDispatch } from "../../../../redux/hooks";
import { DenseFilledTextField } from "../../../Common/StyledComponents";
import Add from "../../../Icons/Add";
import Delete from "../../../Icons/Delete";
import SettingForm from "../../../Pages/Setting/SettingForm";
import { NoMarginHelperText } from "../../Settings/Settings";
import { GroupSettingContext } from "./GroupSettingWrapper";
import PolicySelectionInput from "./PolicySelectionInput";
import { maxPolicyWeight, maxWeightedPolicies, validateWeightedStoragePolicies } from "./weightedStoragePolicy";

// This is a separately implemented EXT capability, not an official Pro
// entitlement. Unknown/older servers retain the existing form unchanged.
const WeightedStoragePolicies = () => {
  const { values, setGroup } = useContext(GroupSettingContext);
  const { t, i18n } = useTranslation("dashboard");
  const dispatch = useAppDispatch();
  const [supported, setSupported] = useState(false);
  const [policies, setPolicies] = useState<StoragePolicy[]>([]);
  const [loading, setLoading] = useState(false);
  const [listFailed, setListFailed] = useState(false);
  const [reload, setReload] = useState(0);
  const firstWeight = useRef<HTMLInputElement>(null);
  const pool = values.settings?.ext_storage_policies ?? [];
  const configured = pool.length > 0;
  const text = (key: string, english: string, chinese: string) =>
    t(`extStorageWeights.${key}`, { defaultValue: i18n.language.startsWith("zh") ? chinese : english });

  useEffect(() => {
    const controller = new AbortController();
    let active = true;
    const timeout = setTimeout(() => controller.abort(), 5000);
    fetch("/api/ext/v1/build", {
      signal: controller.signal,
      credentials: "same-origin",
      redirect: "error",
      cache: "no-store",
      headers: { Accept: "application/json" },
    })
      .then(async (response) => (response.ok ? response.json() : undefined))
      .then((build) => {
        if (active) setSupported(build?.capabilities?.storage_policy_weights === true);
      })
      .catch(() => {})
      .finally(() => clearTimeout(timeout));
    return () => {
      active = false;
      clearTimeout(timeout);
      controller.abort();
    };
  }, []);

  useEffect(() => {
    if (!supported || !configured) return;
    let active = true;
    setLoading(true);
    setListFailed(false);
    dispatch(getStoragePolicyList({ page: 1, page_size: 1000, order_by: "id", order_direction: "asc" }))
      .then((response) => {
        if (active) setPolicies(response.policies);
      })
      .catch(() => {
        if (active) setListFailed(true);
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [supported, configured, reload]);

  const validation = validateWeightedStoragePolicies(pool);
  const messages = {
    size: text("sizeError", "At most 32 policies are allowed.", "最多可配置 32 个存储策略。"),
    policy: text("policyError", "Choose a different valid policy for every row.", "每行必须选择不同的有效存储策略。"),
    weight: text("weightError", "Weights must be integers from 0 to 1,000,000.", "权重必须为 0 到 1,000,000 的整数。"),
    positive: text(
      "positiveError",
      "At least one policy must have a positive weight.",
      "至少一个存储策略的权重必须大于 0。",
    ),
  };
  const error = validation ? messages[validation] : "";
  useEffect(() => {
    firstWeight.current?.setCustomValidity(error);
  }, [error, configured]);

  const available = useMemo(
    () => policies.filter((policy) => !pool.some((entry) => entry.policy_id === policy.id)),
    [policies, pool],
  );
  const update = (next: WeightedStoragePolicy[]) => {
    setGroup((group) => ({ ...group, settings: { ...group.settings, ext_storage_policies: next } }));
  };
  if (!supported) return null;

  return (
    <SettingForm title={text("title", "Storage policy weights", "存储策略权重")} lgWidth={5}>
      <FormControlLabel
        control={
          <Switch
            checked={configured}
            onChange={(_, enabled) =>
              update(enabled ? [{ policy_id: values.edges.storage_policies?.id ?? 0, weight: 1 }] : [])
            }
          />
        }
        label={text("enable", "Use server-selected weighted policies", "启用服务端加权选择")}
      />
      <NoMarginHelperText>
        {text(
          "legacyHint",
          "Leave disabled to keep the existing single-policy behavior. This is a PageNest extension.",
          "关闭时保持现有单策略行为；此功能由本站独立扩展实现。",
        )}
      </NoMarginHelperText>
      <Collapse in={configured} unmountOnExit>
        <Stack spacing={1} sx={{ mt: 1 }}>
          {pool.map((entry, index) => (
            <Stack
              key={index}
              direction={{ xs: "column", sm: "row" }}
              spacing={1}
              alignItems={{ xs: "stretch", sm: "flex-start" }}
            >
              <Stack sx={{ minWidth: 0, flex: 1 }}>
                <PolicySelectionInput
                  value={entry.policy_id}
                  onChange={(policy_id) =>
                    update(pool.map((item, row) => (row === index ? { ...item, policy_id } : item)))
                  }
                  policies={policies}
                  loading={loading}
                  excludedPolicyIds={pool.filter((_, row) => row !== index).map((item) => item.policy_id)}
                  label={text("policyLabel", "Storage policy", "存储策略") + ` ${index + 1}`}
                />
              </Stack>
              <DenseFilledTextField
                label={text("weight", "Weight", "权重")}
                type="number"
                required
                value={Number.isFinite(entry.weight) ? entry.weight : ""}
                inputRef={index === 0 ? firstWeight : undefined}
                inputProps={{ min: 0, max: maxPolicyWeight, step: 1 }}
                error={index === 0 && !!error}
                helperText={index === 0 ? error : undefined}
                sx={{ width: { xs: "100%", sm: 130 }, flexShrink: 0 }}
                onChange={(event) =>
                  update(
                    pool.map((item, row) =>
                      row === index
                        ? { ...item, weight: event.target.value === "" ? NaN : Number(event.target.value) }
                        : item,
                    ),
                  )
                }
              />
              <Tooltip title={text("remove", "Remove policy", "移除策略")}>
                <span>
                  <IconButton
                    aria-label={text("remove", "Remove policy", "移除策略") + ` ${index + 1}`}
                    disabled={pool.length === 1}
                    onClick={() => update(pool.filter((_, row) => row !== index))}
                  >
                    <Delete />
                  </IconButton>
                </span>
              </Tooltip>
            </Stack>
          ))}
          {listFailed && (
            <NoMarginHelperText error>
              {text(
                "loadFailed",
                "The policy list could not be loaded. Existing settings are retained.",
                "策略列表加载失败，现有配置已保留。",
              )}
              <Button size="small" onClick={() => setReload((value) => value + 1)}>
                {text("retry", "Retry", "重试")}
              </Button>
            </NoMarginHelperText>
          )}
          <Button
            size="small"
            variant="outlined"
            startIcon={<Add />}
            sx={{ alignSelf: "flex-start" }}
            disabled={loading || pool.length >= maxWeightedPolicies || available.length === 0}
            onClick={() => {
              if (available[0]) update([...pool, { policy_id: available[0].id, weight: 1 }]);
            }}
          >
            {text("add", "Add policy", "添加策略")}
          </Button>
          <NoMarginHelperText>
            {text(
              "poolHint",
              "A weight of 0 disables a policy. Only active policies in this pool are allowed; the legacy base policy is not additionally allowed. The server filters by file constraints before choosing a policy, and each upload session keeps its selected policy.",
              "权重 0 表示禁用。启用后仅允许池内的有效策略，原单策略不会额外获得授权。服务端会先按文件限制筛选，上传会话创建后固定使用选中的策略。",
            )}
          </NoMarginHelperText>
        </Stack>
      </Collapse>
    </SettingForm>
  );
};

export default WeightedStoragePolicies;
