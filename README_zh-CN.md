# PageNest Drive

[English](README.md)

PageNest Drive 是基于 **Cloudreve 4.3.0** GPLv3 社区版（保持 `IsPro=false`）派生的自托管现代文件与知识工作台，在单一仓库（`github.com/wzf2000/pagenest-drive`）中同时维护 Go 后端与 React/Vite 前端（`assets/`）。

## 核心功能与扩展

在上游 Cloudreve 4.3.0 社区版基础上，PageNest 新增了以下 Wave 1 核心能力与社区扩展（`IsPro=false`）：

- **编辑风界面与工作台体验**：
  - 极简编辑风视觉体系（暖纸底 `#F7F6F2`、森林绿 `#355848`、鼠尾草绿悬浮 `#EAF0EC`、1px 细线、`tabular-nums` 数字对齐与暗色松岩主题）。
  - **`⌘K` 全局命令面板**（`Cmd+K` / `Ctrl+K`）：支持快捷导航、文件搜索、Smart Views、共享空间与令牌管理跳转。
  - **Split Inspector**：侧栏分栏检视器，集中查看文件元数据、SHA-256 哈希、版本与分享交付配置。
- **协作、交付与文件收集**：
  - **文件收集箱（File Requests）**：向外部协作者开放限定目录的上传收集链接，支持大小、类型与有效期限制。
  - **共享空间与交付页 v2（Shared Spaces & Delivery v2）**：多成员协作空间与定制化交付页面（`default` / `gallery` / `reading` 模板）及阅后即焚链接。
  - **Webhooks 事件推送**：支持签名校验、测试投递与投递历史诊断的出站 HTTP 事件通知。
  - **指定活跃用户只读分享与分享快捷方式**（`restricted_shares`、`saved_share_shortcuts`）：面向指定活跃用户的只读访问控制，以及零实体配额占用的收藏入口。
- **全文检索、去重与存储巡检**：
  - **全文检索与 Smart Views**：统一检索文件名与已索引文档正文，支持扩展名、体积、时间筛选及智能视图保存。
  - **重复文件清理（Duplicate Cleaner）**：基于 SHA-256 的重复文件分组检测与安全清理。
  - **存储巡检（Storage Scrub）**：支持定时或按需核验数据库索引与底层存储实体一致性。
- **身份认证、安全审计与可观测性**：
  - **原生 OIDC 单点登录**：标准 OpenID Connect 发现、PKCE 登录与声明/用户组映射。
  - **审计日志（Audit Logs）**：结构化安全事件与文件操作审计记录，支持过滤查询与导出。
  - **Prometheus 可观测性**：暴露 `/metrics` 指标，覆盖存储、检索、上传与运行状态。
  - **细粒度个人访问令牌（PAT）与开发者 CLI（`pagenest-cli`）**：`pn_pat_...` SHA-256 哈希落库、细粒度 scope 权限、严格 `path_prefix` 目录隔离与防提权拦截，配套纯标准库单二进制 CLI（`login`、`whoami`、`ls`、`mkdir`、`upload`、`download`、`sync`、`share`、`search`、`rm`），详见 [`docs/CLI.md`](docs/CLI.md)。
- **自有扩展模块（`IsPro=false`）**：
  - **存储策略权重**（`storage_policy_weights`）：支持按策略资格与权重自动选择存储池。
  - **安全本地导入与保留源**（`scoped_import`、`retained_import_sources`）：支持幂等本地导入，删除网盘索引时保留原始源文件。
- **协议、存储与稳定性修复**：
  - 限次分享下载额度的原子扣减。
  - qBittorrent 5.1 / 5.2 Web API 兼容。
  - 分片上传末片复用同一请求的导航器配置。
  - 并发复制陈旧实体冲突处理与 WebDAV 只读设备属性写入拦截。
  - 阿里云 OSS 分片完成响应丢失后的浏览器端确认恢复。
  - `internal/sqlitecompat` 中针对 `modernc.org/sqlite` v1.30.0 驱动层的查询取消与失败提交回滚修复，以及面向 SQLite 与 MariaDB 11.4+ 的幂等增量 Schema 迁移。
- **PageNest 品牌定制**：
  - 替换默认站点名称、浅/深色标志、标签页图标、PWA 图标及 Service Worker 刷新机制（保留用户自定义站点配置）。

## 从源码构建

### 环境要求

- **Go** `1.23+`
- **Node.js** 与 **Yarn**（按 `assets/yarn.lock`）
- `zip`

### 1. 构建并打包前端静态资源

```bash
cd assets
yarn install --frozen-lockfile
npm_package_name=pagenest-drive-frontend npm_package_version=4.3.0 yarn build
cd ..
zip -r - assets/build > application/statics/assets.zip
```

> 也可以直接执行 `.build/build-assets.sh 4.3.0`。

### 2. 编译后端可执行文件

```bash
CGO_ENABLED=0 go build \
  -trimpath \
  -tags=ext_upload_keep_size \
  -ldflags="-s -w -buildid= -X github.com/wzf2000/pagenest-drive/application/constants.BackendVersion=4.3.0 -X github.com/wzf2000/pagenest-drive/application/constants.LastCommit=1cdccf5" \
  -o pagenest-drive \
  .
```

### 3. 运行

```bash
./pagenest-drive
```

容器部署示例可参考 [`Dockerfile`](Dockerfile) 与 [`docker-compose.yml`](docker-compose.yml)。

### 4. 编译开发者 CLI（`pagenest-cli`，可选）

```bash
go build -mod=readonly -o pagenest-cli ./cmd/pagenest-cli
```

PAT 创建、权限最小化、目录增量同步与命令示例见 [`docs/CLI.md`](docs/CLI.md)。

## 技术栈

- **后端**：Go、Gin、Ent
- **前端**：React、TypeScript、Redux Toolkit、Material UI、Vite

## 许可证与致谢

- 本项目基于 [Cloudreve](https://github.com/cloudreve/Cloudreve) v4.3.0 派生，遵循 **GNU General Public License v3.0** 协议，详见 [`LICENSE`](LICENSE) 与 [`NOTICE`](NOTICE)。
- `internal/sqlitecompat` 基于 `modernc.org/sqlite` v1.30.0 顶层驱动窄改，遵循 **BSD 3-Clause** 协议，详见 [`internal/sqlitecompat/LICENSE`](internal/sqlitecompat/LICENSE)。
- 本软件按“现状（AS IS）”提供，不附带任何明示或暗示担保；第三方依赖许可与商标声明详见 [`NOTICE`](NOTICE)。
