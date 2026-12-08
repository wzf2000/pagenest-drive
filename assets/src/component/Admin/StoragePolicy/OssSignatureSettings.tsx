import { Checkbox, FormControlLabel } from "@mui/material";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import type { PolicySetting } from "../../../api/dashboard";
import { DenseFilledTextField } from "../../Common/StyledComponents";
import SettingForm from "../../Pages/Setting/SettingForm";
import { NoMarginHelperText } from "../Settings/Settings";
import { ossSigningRegionPattern } from "./ossSigningRegion";

interface OssSignatureSettingsProps {
  settings?: PolicySetting;
  onChange: (settings: Pick<PolicySetting, "oss_signature_version" | "region">) => void;
  lgWidth: number;
}

const OssSignatureSettings = ({ settings, onChange, lgWidth }: OssSignatureSettingsProps) => {
  const { t } = useTranslation("dashboard");
  const regionHelpId = useId();
  const enabled = settings?.oss_signature_version === "v4";

  return (
    <>
      <SettingForm lgWidth={lgWidth}>
        <FormControlLabel
          slotProps={{ typography: { variant: "body2" } }}
          control={
            <Checkbox
              size="small"
              checked={enabled}
              onChange={(_, checked) => onChange({ oss_signature_version: checked ? "v4" : undefined })}
            />
          }
          label={t("policy.ossUseSignatureV4")}
        />
        <NoMarginHelperText>{t("policy.ossSignatureV4Des")}</NoMarginHelperText>
      </SettingForm>
      {enabled && (
        <SettingForm title={t("policy.ossSigningRegion")} lgWidth={lgWidth}>
          <DenseFilledTextField
            fullWidth
            required
            value={settings?.region ?? ""}
            onChange={(event) => onChange({ region: event.target.value })}
            slotProps={{
              htmlInput: {
                "aria-label": t("policy.ossSigningRegion"),
                "aria-describedby": regionHelpId,
                pattern: ossSigningRegionPattern,
                spellCheck: false,
              },
            }}
          />
          <NoMarginHelperText id={regionHelpId}>{t("policy.ossSigningRegionDes")}</NoMarginHelperText>
        </SettingForm>
      )}
    </>
  );
};

export default OssSignatureSettings;
