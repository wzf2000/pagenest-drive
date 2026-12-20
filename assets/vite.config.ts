import react from "@vitejs/plugin-react-swc";
import { createHash } from "crypto";
import { promises as fs, readdirSync, readFileSync } from "fs";
import { relative, resolve } from "path";
import { defineConfig } from "vite";
// import mkcert from "vite-plugin-mkcert";
import { VitePWA } from "vite-plugin-pwa";
import { viteStaticCopy } from "vite-plugin-static-copy";

const backend = "http://localhost:5212";

function computeLocaleHash(localesRoot: string): string {
  const hash = createHash("sha256");
  const walk = (dir: string) => {
    const entries = readdirSync(dir, { withFileTypes: true }).sort((a, b) =>
      a.name.localeCompare(b.name),
    );
    for (const entry of entries) {
      const fullPath = resolve(dir, entry.name);
      if (entry.isDirectory()) {
        walk(fullPath);
      } else if (entry.isFile() && entry.name.endsWith(".json")) {
        hash.update(relative(localesRoot, fullPath).replace(/\\/g, "/"));
        hash.update("\0");
        hash.update(readFileSync(fullPath));
        hash.update("\0");
      }
    }
  };
  walk(localesRoot);
  return hash.digest("hex").slice(0, 10);
}

const localeHash = computeLocaleHash(resolve(__dirname, "public/locales"));

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [
    react(),
    VitePWA({
      registerType: "prompt",
      injectRegister: "auto",
      manifest: false,
      workbox: {
        globPatterns: ["**/*.{js,mjs,css,html,ico,png,svg,woff2}"],
        maximumFileSizeToCacheInBytes: 10000000,
        navigateFallback: undefined,
        runtimeCaching: [
          {
            urlPattern: ({request, sameOrigin, url}) =>
              sameOrigin && request.mode === "navigate" &&
              !/^\/(?:api|dav|f|s|vault)(?:\/|$)/.test(url.pathname) && !/\/[^/]+\.[^/]+$/.test(url.pathname),
            handler: "NetworkOnly",
            options: {precacheFallback: {fallbackURL: "/index.html"}},
          },
        ],
      },
      devOptions: {
        enabled: true,
      },
    }),
    viteStaticCopy({
      targets: [
        {
          src: "node_modules/pdfjs-dist/build/*.mjs",
          dest: "assets/pdfjs",
        },
      ],
    }),
    {
      name: "load-stylesheet-async",
      transformIndexHtml(html) {
        return html.replace(
          /<link rel="stylesheet" crossorigin href="(.+?)">/g,
          `<link rel="stylesheet" crossorigin href="$1" media="print" onload="this.media='all'">`,
        );
      },
    },
    {
      name: "generate-version",
      async writeBundle(outputOptions) {
        const version = {
          name: process.env.npm_package_name,
          version: process.env.npm_package_version,
        };
        const path = resolve(__dirname, outputOptions.dir, "version.json");
        await fs.writeFile(path, JSON.stringify(version));
      },
    },
    // mkcert({
    //   hosts: ["dev.example.com"],
    // }),
  ],
  css: {
    postcss: {
      plugins: [],
    },
  },
  define: {
    __ASSETS_VERSION__: JSON.stringify(process.env.npm_package_version),
    __LOCALE_HASH__: JSON.stringify(localeHash),
  },
  build: {
    outDir: "build", // keep same as v3 with minimal changes
    rollupOptions: {
      output: {
        manualChunks: (id) => {
          if (id.includes("monaco-editor")) {
            return `monaco`;
          }
          if (id.includes("@codemirror")) {
            return "codemirror";
          }
          if (
            id.includes("excalidraw") ||
            id.includes("browser-fs-access") ||
            id.includes("image-blob-reduce") ||
            id.includes("pica")
          ) {
            return "excalidraw";
          }
          if (id.includes("mermaid") || id.includes("katex")) {
            return "mermaid";
          }
        },
      },
    },
  },
  server: {
    host: "0.0.0.0",
    cors: false,
    proxy: {
      "/api": { target: backend },
      "/s/": { target: backend },
      "/f/": { target: backend },
      "/manifest.json": { target: backend },
    },
  },
});
