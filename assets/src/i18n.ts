import i18n from "i18next";
import { initReactI18next } from "react-i18next";

import Backend from "i18next-http-backend";
// eslint-disable-next-line @typescript-eslint/ban-ts-ignore
// @ts-ignore
import LanguageDetector from "i18next-browser-languagedetector";
import ChainedBackend from "i18next-chained-backend";
import LocalStorageBackend from "i18next-localstorage-backend";

const localeVersion =
  typeof __LOCALE_HASH__ === "string" && __LOCALE_HASH__.length > 0 ? __LOCALE_HASH__ : "dev";

const localeSource = { loadPath: `/locales/{{lng}}/{{ns}}.json?v=${localeVersion}` };

// Purge legacy unversioned i18next localStorage entries so returning browsers never render stale/raw keys.
try {
  if (typeof window !== "undefined" && window.localStorage) {
    const legacyPrefixes = ["pagenest_2_i18next_", "i18next_res_"];
    const keysToRemove: string[] = [];
    for (let i = 0; i < window.localStorage.length; i += 1) {
      const key = window.localStorage.key(i);
      if (key && legacyPrefixes.some((p) => key.startsWith(p))) {
        keysToRemove.push(key);
      }
    }
    keysToRemove.forEach((key) => window.localStorage.removeItem(key));
  }
} catch {
  // Ignore storage access errors in private/restricted browser contexts.
}

// eslint-disable-next-line @typescript-eslint/ban-ts-ignore
// @ts-ignore
i18n
  .use(ChainedBackend)
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    fallbackLng: "en-US",
    debug: process.env.NODE_ENV === "development",
    ns: ["common", "application", "dashboard"],
    load: "currentOnly",
    defaultNS: "application",
    interpolation: {
      escapeValue: false,
    },
    backend: {
      backends: process.env.NODE_ENV === "development" ? [Backend] : [LocalStorageBackend, Backend],
      backendOptions:
        process.env.NODE_ENV === "development"
          ? [localeSource]
          : [
              {
                prefix: "pagenest_i18next_",
                defaultVersion: localeVersion,
                expirationTime: 7 * 24 * 60 * 60 * 1000,
              },
              localeSource,
            ],
    },
  });

i18n.on("languageChanged", (lng) => {
  document.documentElement.setAttribute("lang", lng);
});

export const languages = [
  {
    code: "en-US",
    displayName: "English",
  },
  {
    code: "zh-CN",
    displayName: "简体中文",
  },
  {
    code: "zh-TW",
    displayName: "繁體中文",
  },
  {
    code: "ja-JP",
    displayName: "日本語",
  },
];

export default i18n;
