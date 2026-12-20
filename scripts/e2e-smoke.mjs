#!/usr/bin/env node
/**
 * PageNest Drive Zero-Dependency CDP End-to-End Smoke Regression Suite
 *
 * Uses only Node built-in modules + global fetch/WebSocket + local Chrome/Chromium
 * + a compiled PageNest Drive binary against an isolated temporary SQLite database.
 *
 * Usage:
 *   node scripts/e2e-smoke.mjs --bin ./pagenest-drive [--port 5289] [--shots /tmp/shots] [--chrome /path/to/chrome]
 */

import { spawn } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";

function parseArgs(argv) {
  const opts = {
    bin: "",
    port: 0,
    shots: "",
    chrome: "",
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "--bin" && argv[i + 1]) opts.bin = path.resolve(argv[++i]);
    else if (arg === "--port" && argv[i + 1]) opts.port = Number(argv[++i]);
    else if (arg === "--shots" && argv[i + 1]) opts.shots = path.resolve(argv[++i]);
    else if (arg === "--chrome" && argv[i + 1]) opts.chrome = argv[++i];
    else if (arg === "--help" || arg === "-h") {
      console.log("Usage: node scripts/e2e-smoke.mjs --bin <path> [--port <num>] [--shots <dir>] [--chrome <path>]");
      process.exit(0);
    }
  }
  if (!opts.bin || !fs.existsSync(opts.bin)) {
    throw new Error(`Missing or non-existent --bin path: ${opts.bin}`);
  }
  return opts;
}

function findChromeBinary(preferred) {
  const candidates = [
    preferred,
    process.env.CHROME_PATH,
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
  ].filter(Boolean);
  for (const c of candidates) {
    if (fs.existsSync(c)) return c;
  }
  throw new Error("Could not locate Chrome/Chromium executable (pass --chrome <path>).");
}

function findFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      srv.close((err) => {
        if (err) reject(err);
        else resolve(addr.port);
      });
    });
    srv.on("error", reject);
  });
}

async function waitForHttp(url, timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url);
      if (res.ok) return res;
    } catch {
      // Retry until ready.
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`Timed out waiting for ${url}`);
}

function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

/**
 * Minimal zero-dependency ZIP central directory entry reader (checks PK\x03\x04 + lists filenames).
 */
function inspectZipEntries(buf) {
  if (buf.length < 22 || buf[0] !== 0x50 || buf[1] !== 0x4b || buf[2] !== 0x03 || buf[3] !== 0x04) {
    throw new Error("Response buffer does not start with a valid PKZIP local file header.");
  }
  let eocdOffset = -1;
  for (let i = buf.length - 22; i >= Math.max(0, buf.length - 65557); i--) {
    if (buf[i] === 0x50 && buf[i + 1] === 0x4b && buf[i + 2] === 0x05 && buf[i + 3] === 0x06) {
      eocdOffset = i;
      break;
    }
  }
  if (eocdOffset < 0) {
    throw new Error("ZIP end-of-central-directory record not found.");
  }
  const cdOffset = buf.readUInt32LE(eocdOffset + 16);
  const totalEntries = buf.readUInt16LE(eocdOffset + 10);
  const names = [];
  let cursor = cdOffset;
  for (let i = 0; i < totalEntries; i++) {
    if (buf.readUInt32LE(cursor) !== 0x02014b50) break;
    const nameLen = buf.readUInt16LE(cursor + 28);
    const extraLen = buf.readUInt16LE(cursor + 30);
    const commentLen = buf.readUInt16LE(cursor + 32);
    const name = buf.subarray(cursor + 46, cursor + 46 + nameLen).toString("utf8");
    names.push(name);
    cursor += 46 + nameLen + extraLen + commentLen;
  }
  return names;
}

class CDPClient {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.events = [];
    this.pageErrors = [];
    this.consoleErrors = [];
  }

  async connect() {
    await new Promise((resolve, reject) => {
      this.ws.addEventListener("open", resolve, { once: true });
      this.ws.addEventListener("error", reject, { once: true });
    });
    this.ws.addEventListener("message", (evt) => {
      const msg = JSON.parse(String(evt.data));
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) reject(new Error(msg.error.message || JSON.stringify(msg.error)));
        else resolve(msg.result);
      } else if (msg.method) {
        if (msg.method === "Runtime.exceptionThrown") {
          const text = msg.params?.exceptionDetails?.exception?.description || msg.params?.exceptionDetails?.text || "Uncaught exception";
          this.pageErrors.push(text);
        } else if (msg.method === "Runtime.consoleAPICalled" && msg.params?.type === "error") {
          const txt = (msg.params.args || []).map((a) => a.value ?? a.description ?? "").join(" ");
          if (txt && !txt.includes("favicon") && !txt.includes("SW registration")) {
            this.consoleErrors.push(txt);
          }
        }
      }
    });
  }

  send(method, params = {}) {
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  async eval(expression) {
    const res = await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true,
    });
    if (res.exceptionDetails) {
      throw new Error(`JS eval exception: ${res.exceptionDetails.text}`);
    }
    return res.result?.value;
  }

  async waitFor(expression, timeoutMs = 15000, label = expression) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const ok = await this.eval(`Boolean(${expression})`).catch(() => false);
      if (ok) return true;
      await sleep(150);
    }
    throw new Error(`Timed out waiting for condition: ${label}`);
  }

  async navigate(url, waitExpr = "document.body && document.body.innerText.trim().length > 0") {
    await this.send("Page.navigate", { url });
    await sleep(400);
    await this.waitFor(waitExpr, 15000, `navigate ${url}`);
    await sleep(350);
  }

  async screenshot(outPath) {
    const res = await this.send("Page.captureScreenshot", { format: "png" });
    fs.mkdirSync(path.dirname(outPath), { recursive: true });
    fs.writeFileSync(outPath, Buffer.from(res.data, "base64"));
  }

  close() {
    try {
      this.ws.close();
    } catch {
      // Ignore close errors.
    }
  }
}

async function apiJson(baseUrl, method, apiPath, body, token) {
  const headers = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (token) headers["Authorization"] = `Bearer ${token}`;
  const res = await fetch(`${baseUrl}${apiPath}`, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  const json = await res.json();
  if (!res.ok || (typeof json.code === "number" && json.code !== 0)) {
    throw new Error(`API ${method} ${apiPath} failed: HTTP ${res.status} code=${json.code} msg=${json.msg}`);
  }
  return json.data;
}

async function apiUploadRaw(baseUrl, remotePath, content, token) {
  const res = await fetch(`${baseUrl}/api/ext/v1/cli/upload?path=${encodeURIComponent(remotePath)}&overwrite=true`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "text/markdown; charset=utf-8",
    },
    body: Buffer.from(content, "utf8"),
  });
  const json = await res.json();
  if (!res.ok || json.code !== 0) {
    throw new Error(`Upload ${remotePath} failed: HTTP ${res.status} code=${json.code} msg=${json.msg}`);
  }
  return json.data;
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const chromeBin = findChromeBinary(opts.chrome);
  const port = opts.port > 0 ? opts.port : await findFreePort();
  const cdpPort = await findFreePort();
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "pagenest-e2e-"));
  const dataDir = path.join(tmpDir, "data");
  const chromeProfile = path.join(tmpDir, "chrome");
  fs.mkdirSync(dataDir, { recursive: true });
  fs.mkdirSync(chromeProfile, { recursive: true });
  if (opts.shots) fs.mkdirSync(opts.shots, { recursive: true });

  const confPath = path.join(dataDir, "conf.ini");
  fs.writeFileSync(
    confPath,
    [
      "[System]",
      "Mode = master",
      `Listen = 127.0.0.1:${port}`,
      "Debug = false",
      "[Database]",
      "Type = sqlite",
      `DBFile = ${path.join(dataDir, "pagenest.db")}`,
      "",
    ].join("\n"),
    "utf8",
  );

  const baseUrl = `http://127.0.0.1:${port}`;
  const serverLogs = [];
  const summary = {
    ok: false,
    baseUrl,
    port,
    checks: {},
    screenshots: [],
    pageErrors: [],
    consoleErrors: [],
  };

  let serverProc = null;
  let chromeProc = null;
  let cdp = null;

  try {
    // 1. Start isolated PageNest server.
    serverProc = spawn(opts.bin, ["server", "-c", confPath], {
      cwd: dataDir,
      stdio: ["ignore", "pipe", "pipe"],
    });
    serverProc.stdout.on("data", (d) => serverLogs.push(String(d)));
    serverProc.stderr.on("data", (d) => serverLogs.push(String(d)));

    const buildRes = await waitForHttp(`${baseUrl}/api/ext/v1/build`, 25000);
    const buildInfo = await buildRes.json();
    const caps = buildInfo.capabilities || {};
    for (const key of ["portable_knowledge_export", "pinned_quick_access", "optimized_chunk_splitting"]) {
      if (caps[key] !== true) {
        throw new Error(`/api/ext/v1/build missing capability ${key}: true`);
      }
    }
    summary.checks.buildCapabilities = {
      ok: true,
      upstream_version: buildInfo.upstream_version,
      portable_knowledge_export: caps.portable_knowledge_export,
      pinned_quick_access: caps.pinned_quick_access,
      optimized_chunk_splitting: caps.optimized_chunk_splitting,
    };

    // 2. Register first user (admin) & login.
    const adminEmail = "smoke-admin@example.com";
    const adminPass = "SmokePass!2026";
    await apiJson(baseUrl, "POST", "/api/v4/user", {
      email: adminEmail,
      password: adminPass,
      language: "zh-CN",
    });
    const loginData = await apiJson(baseUrl, "POST", "/api/v4/session/token", {
      email: adminEmail,
      password: adminPass,
    });
    const token = loginData.token.access_token;

    // 3. Seed realistic workspace data via API (including /vault note to prove exclusion).
    await apiJson(baseUrl, "POST", "/api/ext/v1/cli/mkdir", { path: "/Research", parents: true }, token);
    await apiJson(baseUrl, "POST", "/api/ext/v1/cli/mkdir", { path: "/Reading-Notes", parents: true }, token);
    await apiJson(baseUrl, "POST", "/api/ext/v1/cli/mkdir", { path: "/vault", parents: true }, token);

    const idxUpload = await apiUploadRaw(
      baseUrl,
      "/Research/Systems-Index.md",
      "---\ntitle: Systems Index\n---\n\n# Distributed Systems Index\n\nCore reading roadmap connecting [[Consensus-Notes]] and [[Storage-Engines]].\n",
      token,
    );
    const consensusUpload = await apiUploadRaw(
      baseUrl,
      "/Research/Consensus-Notes.md",
      "# Consensus Notes\n\nRaft leader election, log matching, and safety proofs. Back to [[Systems-Index]].\n",
      token,
    );
    await apiUploadRaw(
      baseUrl,
      "/Reading-Notes/Storage-Engines.md",
      "# Storage Engines\n\nLSM-Trees vs B+Trees write amplification trade-offs.\n",
      token,
    );
    await apiUploadRaw(
      baseUrl,
      "/vault/Private-Secret.md",
      "# Private Vault Secret\n\nMUST NEVER BE EXPORTED.\n",
      token,
    );

    const idxId = idxUpload.file.id;
    const consensusId = consensusUpload.file.id;

    // Star Systems-Index.md, pin /Research and /Reading-Notes folders, add banner colors.
    await apiJson(baseUrl, "POST", "/api/ext/v1/files/star", { file_ids: [idxId] }, token);
    const bannerSage = "sage";
    const bannerSand = "sand";
    await apiJson(baseUrl, "PUT", "/api/ext/v1/folders/preferences", {
      uri: "cloudreve://my/Research",
      banner_color: bannerSage,
      banner_desc: "Distributed systems papers, design notes, and architecture logs.",
      view: "bookshelf",
    }, token);
    await apiJson(baseUrl, "PUT", "/api/ext/v1/folders/preferences", {
      uri: "cloudreve://my/Reading-Notes",
      banner_color: bannerSand,
    }, token);
    await apiJson(baseUrl, "POST", "/api/ext/v1/folders/pin", {
      uris: ["cloudreve://my/Research", "cloudreve://my/Reading-Notes"],
    }, token);

    const pinnedList = await apiJson(baseUrl, "GET", "/api/ext/v1/folders/pinned", undefined, token);
    if (!pinnedList || pinnedList.total !== 2) {
      throw new Error(`Expected 2 pinned folders, got ${JSON.stringify(pinnedList)}`);
    }
    summary.checks.folderPinsAPI = { ok: true, total: pinnedList.total };

    // Add reading progress + highlight annotation.
    await apiJson(baseUrl, "PUT", "/api/ext/v1/reading/progress", {
      file_id: idxId,
      file_name: "Systems-Index.md",
      file_uri: "cloudreve://my/Research/Systems-Index.md",
      kind: "markdown",
      percent: 62,
      scrollRatio: 0.62,
      headingText: "Distributed Systems Index",
    }, token);
    await apiJson(baseUrl, "POST", "/api/ext/v1/reading/annotations", {
      file_id: consensusId,
      file_name: "Consensus-Notes.md",
      file_uri: "cloudreve://my/Research/Consensus-Notes.md",
      kind: "markdown",
      type: "highlight",
      anchor: { headingText: "Consensus Notes" },
      quote: "Raft guarantees safety under all non-Byzantine conditions including network delays and partitions.",
      note: "Compare safety property with Paxos quorum intersection.",
      color: "sage",
    }, token);

    // Trigger full-text reindex so graph tab populates cleanly.
    await apiJson(baseUrl, "POST", "/api/ext/v1/search/reindex", {}, token);
    await sleep(600);

    // 4. Verify streaming portable knowledge vault export ZIP directly.
    const exportResp = await fetch(`${baseUrl}/api/ext/v1/knowledge/export-vault`, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        scope: "all",
        include_highlights: true,
        include_moc: true,
        include_graph: true,
      }),
    });
    const exportCT = (exportResp.headers.get("content-type") || "").toLowerCase();
    if (!exportResp.ok || !exportCT.includes("application/zip")) {
      throw new Error(`Export vault failed: HTTP ${exportResp.status} content-type=${exportCT}`);
    }
    const zipBuf = Buffer.from(await exportResp.arrayBuffer());
    const zipEntries = inspectZipEntries(zipBuf);
    for (const reqEntry of [
      "Research/Systems-Index.md",
      "Research/Consensus-Notes.md",
      "Reading-Notes/Storage-Engines.md",
      "README-MOC.md",
      "knowledge-graph.json",
      "Reading-Highlights/Consensus-Notes.md",
    ]) {
      if (!zipEntries.includes(reqEntry)) {
        throw new Error(`ZIP missing expected entry "${reqEntry}". Found: ${zipEntries.join(", ")}`);
      }
    }
    if (zipEntries.some((e) => e.toLowerCase().startsWith("vault/"))) {
      throw new Error(`SECURITY VIOLATION: ZIP leaked /vault entry: ${zipEntries.join(", ")}`);
    }
    summary.checks.knowledgeExportZIP = {
      ok: true,
      bytes: zipBuf.length,
      entriesCount: zipEntries.length,
      entries: zipEntries,
    };

    // 5. Launch headless Chrome & connect via native WebSocket CDP.
    chromeProc = spawn(
      chromeBin,
      [
        "--headless=new",
        "--disable-gpu",
        "--no-sandbox",
        "--disable-dev-shm-usage",
        "--window-size=1440,900",
        `--remote-debugging-port=${cdpPort}`,
        `--user-data-dir=${chromeProfile}`,
        "about:blank",
      ],
      { stdio: "ignore" },
    );

    const targetsRes = await waitForHttp(`http://127.0.0.1:${cdpPort}/json/list`, 15000);
    const targets = await targetsRes.json();
    const pageTarget = targets.find((t) => t.type === "page") || targets[0];
    if (!pageTarget?.webSocketDebuggerUrl) {
      throw new Error("Chrome CDP target did not expose webSocketDebuggerUrl");
    }

    cdp = new CDPClient(pageTarget.webSocketDebuggerUrl);
    await cdp.connect();
    await cdp.send("Page.enable");
    await cdp.send("Runtime.enable");
    await cdp.send("Emulation.setDeviceMetricsOverride", {
      width: 1440,
      height: 900,
      deviceScaleFactor: 2,
      mobile: false,
    });

    // Inject authenticated session + preferred language zh-CN into localStorage on same origin.
    await cdp.navigate(`${baseUrl}/session`);
    const sessionState = {
      current: loginData.user.id,
      sessions: {
        [loginData.user.id]: {
          user: loginData.user,
          token: loginData.token,
          settings: {
            preferred_dark_mode: false,
          },
        },
      },
      anonymousSettings: {},
    };
    await cdp.eval(`
      localStorage.setItem("cloudreve_session", ${JSON.stringify(JSON.stringify(sessionState))});
      localStorage.setItem("i18nextLng", "zh-CN");
      localStorage.setItem("pagenest_onboarding_v1_${loginData.user.id}", "done");
      true;
    `);

    // 6. Visit /home, verify pinned sidebar section appears & capture shot.
    await cdp.navigate(`${baseUrl}/home`, `document.querySelector('[data-testid="sidebar-pinned-folders"]') !== null`);
    const pinnedText = await cdp.eval(`document.querySelector('[data-testid="sidebar-pinned-folders"]')?.innerText || ""`);
    if (!pinnedText.includes("Research")) {
      throw new Error(`Sidebar pinned section did not show "Research": ${pinnedText}`);
    }
    if (opts.shots) {
      const p = path.join(opts.shots, "home-pinned.png");
      await cdp.screenshot(p);
      summary.screenshots.push(p);
    }
    summary.checks.homeAndPinnedSidebar = { ok: true };

    // 7. Visit /knowledge tabs (overview, annotations, graph, offline) + Export dialog shot.
    await cdp.navigate(`${baseUrl}/knowledge`, `document.querySelector('[data-testid="open-export-vault-dialog"]') !== null`);
    await sleep(600);
    if (opts.shots) {
      const p = path.join(opts.shots, "knowledge-overview.png");
      await cdp.screenshot(p);
      summary.screenshots.push(p);
    }

    for (const tab of ["annotations", "graph", "offline"]) {
      await cdp.navigate(`${baseUrl}/knowledge?tab=${tab}`);
      await sleep(500);
    }
    await cdp.navigate(`${baseUrl}/knowledge`, `document.querySelector('[data-testid="open-export-vault-dialog"]') !== null`);
    await sleep(600);
    await cdp.eval(`document.querySelector('[data-testid="open-export-vault-dialog"]').click()`);
    await cdp.waitFor(`document.querySelector('[data-testid="confirm-export-vault"]') !== null`, 10000, "export dialog");
    await sleep(400);
    if (opts.shots) {
      const p = path.join(opts.shots, "14-v3-knowledge-export.png");
      await cdp.screenshot(p);
      summary.screenshots.push(p);
    }
    summary.checks.knowledgeHubAndExportDialog = { ok: true };

    // 8. Visit secondary routes to verify lazy chunks resolve cleanly with zero exceptions.
    const routeChecks = ["/smart-views", "/guide", "/settings?tab=preference", "/admin/lifecycle", "/admin/backup"];
    for (const route of routeChecks) {
      await cdp.navigate(`${baseUrl}${route}`);
      await sleep(400);
      const len = await cdp.eval(`document.body.innerText.trim().length`);
      if (!len || len < 10) {
        throw new Error(`Route ${route} rendered empty body`);
      }
    }
    summary.checks.lazyRoutes = { ok: true, routes: routeChecks };

    // 9. Dark mode & mobile 390x844 horizontal overflow check.
    await cdp.eval(`
      const s = JSON.parse(localStorage.getItem("cloudreve_session"));
      s.sessions[s.current].settings.preferred_dark_mode = true;
      localStorage.setItem("cloudreve_session", JSON.stringify(s));
      true;
    `);
    await cdp.send("Emulation.setDeviceMetricsOverride", {
      width: 1440,
      height: 900,
      deviceScaleFactor: 2,
      mobile: false,
    });
    await cdp.navigate(`${baseUrl}/knowledge`);
    await sleep(500);
    if (opts.shots) {
      const p = path.join(opts.shots, "knowledge-dark.png");
      await cdp.screenshot(p);
      summary.screenshots.push(p);
    }

    await cdp.send("Emulation.setDeviceMetricsOverride", {
      width: 390,
      height: 844,
      deviceScaleFactor: 2,
      mobile: true,
    });
    const mobileOverflows = {};
    for (const route of ["/home", "/knowledge"]) {
      await cdp.navigate(`${baseUrl}${route}`);
      await sleep(500);
      const metrics = await cdp.eval(`({ sw: document.documentElement.scrollWidth, iw: window.innerWidth })`);
      mobileOverflows[route] = metrics;
      if (metrics.sw > metrics.iw + 1) {
        throw new Error(`Mobile horizontal overflow on ${route}: scrollWidth=${metrics.sw} innerWidth=${metrics.iw}`);
      }
    }
    if (opts.shots) {
      const p = path.join(opts.shots, "knowledge-mobile.png");
      await cdp.screenshot(p);
      summary.screenshots.push(p);
    }
    summary.checks.darkAndMobileOverflow = { ok: true, mobileOverflows };

    summary.pageErrors = cdp.pageErrors;
    summary.consoleErrors = cdp.consoleErrors;
    if (cdp.pageErrors.length > 0 || cdp.consoleErrors.length > 0) {
      throw new Error(
        `Runtime errors detected: pageErrors=${JSON.stringify(cdp.pageErrors)} consoleErrors=${JSON.stringify(cdp.consoleErrors)}`,
      );
    }

    summary.ok = true;
    console.log(JSON.stringify(summary, null, 2));
  } catch (err) {
    summary.error = err instanceof Error ? err.message : String(err);
    summary.pageErrors = cdp?.pageErrors ?? [];
    summary.consoleErrors = cdp?.consoleErrors ?? [];
    if (serverLogs.length > 0 && !summary.ok) {
      summary.serverTail = serverLogs.join("").slice(-1500);
    }
    console.error(JSON.stringify(summary, null, 2));
    process.exitCode = 1;
  } finally {
    if (cdp) cdp.close();
    if (chromeProc) chromeProc.kill("SIGTERM");
    if (serverProc) serverProc.kill("SIGTERM");
    await sleep(300);
    try {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    } catch {
      // Best-effort cleanup.
    }
  }
}

await main();
