import { Alert, Box, Button, Chip, FormControlLabel, Stack, Switch } from "@mui/material";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getShareInfo } from "../../../../api/api";
import { findExtShareRecipient, getExtShareCapabilities, ExtShareAccess } from "../../../../api/extShare";
import { useAppDispatch } from "../../../../redux/hooks";
import SessionManager from "../../../../session";
import { DenseFilledTextField } from "../../../Common/StyledComponents";
import { NoMarginHelperText } from "../../../Admin/Settings/Settings";

interface RestrictedShareAccessProps {
  open: boolean;
  uri: string;
  editingId?: string;
  password?: string;
  initial?: ExtShareAccess;
  draft?: ExtShareAccess;
  onChange: (access: ExtShareAccess) => void;
  disabled?: boolean;
}

const empty = (): ExtShareAccess => ({ enabled: false, user_ids: [] });

// Access is a separate draft from link expiry/password. Reading a current ACL
// never makes it dirty: unrelated edits therefore omit ext_access on UPDATE.
const RestrictedShareAccess = ({
  open,
  uri,
  editingId,
  password,
  initial,
  draft,
  onChange,
  disabled,
}: RestrictedShareAccessProps) => {
  const { t, i18n } = useTranslation("application");
  const dispatch = useAppDispatch();
  const [supported, setSupported] = useState(false);
  const [fetched, setFetched] = useState<ExtShareAccess>();
  const [fetchedKey, setFetchedKey] = useState<string>();
  const [loading, setLoading] = useState(false);
  const [email, setEmail] = useState("");
  const [names, setNames] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const generation = useRef(0);
  const label = (key: string, english: string, chinese: string) =>
    t(`extRestrictedShare.${key}`, { defaultValue: i18n.language.startsWith("zh") ? chinese : english });
  const key = `${SessionManager.currentLoginOrNull()?.user.id ?? ""}|${uri}|${editingId ?? "new"}`;
  const known = !editingId || initial !== undefined || fetchedKey === key;
  const value = draft ?? initial ?? (fetchedKey === key ? fetched : undefined) ?? empty();

  useEffect(() => {
    const current = ++generation.current;
    let active = true;
    setFetched(undefined);
    setFetchedKey(undefined);
    setEmail("");
    setNames({});
    setError("");
    setLoading(false);
    if (!open)
      return () => {
        active = false;
      };
    const actor = SessionManager.currentLoginOrNull()?.user.id;
    getExtShareCapabilities()
      .then(async (capabilities) => {
        if (!active || generation.current !== current) return;
        setSupported(capabilities.restricted_shares === true);
        if (!capabilities.restricted_shares || !editingId || initial !== undefined || !actor) return;
        // Public info conceals recipients. The existing owner_extended request
        // returns this setting only to the real owner, without scanning lists.
        setLoading(true);
        try {
          const share = await dispatch(getShareInfo(editingId, password, false, true));
          if (!active || generation.current !== current || SessionManager.currentLoginOrNull()?.user.id !== actor)
            return;
          if (share.id === editingId && share.owner.id === actor) {
            setFetched(
              share.ext_access
                ? { enabled: share.ext_access.enabled, user_ids: [...share.ext_access.user_ids] }
                : empty(),
            );
            setFetchedKey(key);
          }
        } catch {
          // The API wrapper already displays its redacted error. Keep the prior
          // restriction untouched rather than guessing that this share is public.
        } finally {
          if (active && generation.current === current) setLoading(false);
        }
      })
      .catch(() => {
        if (active) setSupported(false);
      });
    return () => {
      active = false;
      generation.current++;
    };
  }, [open, uri, editingId, password]);

  const add = async () => {
    if (disabled || loading || !known || !value.enabled || value.user_ids.length >= 32 || !email.trim()) return;
    if (!input.current?.checkValidity()) {
      input.current?.reportValidity();
      return;
    }
    const current = generation.current;
    const actor = SessionManager.currentLoginOrNull()?.user.id;
    if (!actor) return;
    setLoading(true);
    setError("");
    try {
      // Exact email is sent only after this explicit user action, never while
      // typing. No prefix search or admin-only user endpoint is used.
      const recipient = await dispatch(findExtShareRecipient({ uri, email: email.trim() }));
      if (current !== generation.current || SessionManager.currentLoginOrNull()?.user.id !== actor) return;
      if (!recipient?.id || recipient.id === actor) {
        setError(label("owner", "The owner already has access.", "分享者本人已具有访问权限。"));
        return;
      }
      if (value.user_ids.includes(recipient.id)) {
        setError(label("duplicate", "This account has already been added.", "该账号已在名单中。"));
        return;
      }
      setNames((previous) => ({ ...previous, [recipient.id]: recipient.nickname || recipient.id }));
      onChange({ enabled: true, user_ids: [...value.user_ids, recipient.id] });
      setEmail("");
    } catch {
      // Normal API error handling must not turn this into an unhandled promise.
    } finally {
      if (current === generation.current) setLoading(false);
    }
  };

  if (!open || !supported) return null;
  return (
    <Box sx={{ mt: 2 }}>
      {!known ? (
        <Alert severity="info" sx={{ typography: "body2" }}>
          {loading
            ? label("loading", "Loading the current account restrictions…", "正在读取当前访问名单…")
            : label(
                "unknown",
                "The current restrictions could not be loaded. They will remain unchanged; manage recipients from My shares.",
                "当前名单未加载，保存时会保留原限制；可从“我的分享”管理名单。",
              )}
        </Alert>
      ) : (
        <Stack spacing={1}>
          <FormControlLabel
            control={
              <Switch
                disabled={disabled || loading}
                checked={value.enabled}
                onChange={(_, enabled) => onChange({ enabled, user_ids: enabled ? [...value.user_ids] : [] })}
              />
            }
            label={label("enable", "Read-only access for specified accounts only", "仅指定账号可只读访问")}
          />
          <NoMarginHelperText>
            {label(
              "scope",
              "This controls access to this share, not editor or full collaboration permissions. Disabling it clears the list and returns to the usual link/password rules.",
              "此项仅限制分享访问，不授予编辑或完整协作权限。关闭会清空名单，恢复原链接与密码访问规则。",
            )}
          </NoMarginHelperText>
          {value.enabled && (
            <>
              <Alert severity="info" sx={{ typography: "body2" }}>
                {value.user_ids.length === 0
                  ? label(
                      "ownerOnly",
                      "No accounts have been added: only the owner can access this share.",
                      "名单为空时，仅分享者本人可访问，不会自动变为公开分享。",
                    )
                  : label(
                      "readOnly",
                      "Recipients must sign in to the specified account. Existing password and expiration rules still apply.",
                      "接收者须登录指定账号，原密码与过期规则仍然有效。",
                    )}
              </Alert>
              <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
                {value.user_ids.map((id) => (
                  <Chip
                    key={id}
                    size="small"
                    label={names[id] ?? `#${id}`}
                    onDelete={
                      disabled || loading
                        ? undefined
                        : () => onChange({ enabled: true, user_ids: value.user_ids.filter((item) => item !== id) })
                    }
                  />
                ))}
              </Box>
              <Stack direction="row" spacing={1} alignItems="flex-start">
                <DenseFilledTextField
                  type="email"
                  inputRef={input}
                  fullWidth
                  autoComplete="off"
                  label={label("email", "Exact account email", "完整账号邮箱")}
                  value={email}
                  disabled={disabled || loading || value.user_ids.length >= 32}
                  error={!!error}
                  helperText={error || `${value.user_ids.length}/32`}
                  onChange={(event) => {
                    setEmail(event.target.value);
                    setError("");
                  }}
                  onKeyDown={(event) => {
                    if (event.key === "Enter") {
                      event.preventDefault();
                      event.stopPropagation();
                      void add();
                    }
                  }}
                />
                <Button
                  type="button"
                  variant="outlined"
                  disabled={disabled || loading || value.user_ids.length >= 32 || !email.trim()}
                  onClick={() => void add()}
                >
                  {label("add", "Add", "添加")}
                </Button>
              </Stack>
            </>
          )}
        </Stack>
      )}
    </Box>
  );
};

export default RestrictedShareAccess;
