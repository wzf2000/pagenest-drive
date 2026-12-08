# PageNest

[English](README.md)

PageNest 是基于 **Cloudreve 4.3.0** GPLv3 社区版（保持 `IsPro=false`）派生的自托管网盘与文件分享应用，在单一仓库中同时维护 Go 后端与 React/Vite 前端（`assets/`）。

## 主要扩展与修复

在上游 Cloudreve 4.3.0 社区版基础上，本分支包含以下改动：

- **自有扩展模块（`IsPro=false`）**：
  - **存储策略权重**（`storage_policy_weights`）：支持按策略资格与权重自动选择存储池。
  - **安全本地导入与保留源**（`scoped_import`、`retained_import_sources`）：支持幂等本地导入，删除网盘索引时保留原始源文件。
  - **指定活跃用户只读分享**（`restricted_shares`）：面向指定活跃用户的只读访问控制。
  - **保存分享快捷方式**（`saved_share_shortcuts`）：零独立实体、不重复占用配额的分享收藏入口。
- **协议、存储与稳定性修复**：
  - 限次分享下载额度的原子扣减。
  - qBittorrent 5.1 / 5.2 Web API 兼容。
  - 分片上传末片复用同一请求的导航器配置。
  - 并发复制陈旧实体冲突处理与 WebDAV 只读设备属性写入拦截。
  - 阿里云 OSS 分片完成响应丢失后的浏览器端确认恢复。
  - `internal/sqlitecompat` 中针对 `modernc.org/sqlite` v1.30.0 驱动层的查询取消与失败提交回滚修复。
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
npm_package_name=cloudreve-frontend npm_package_version=4.3.0 yarn build
cd ..
zip -r - assets/build > application/statics/assets.zip
```

> 也可以直接执行 `.build/build-assets.sh 4.3.0`。

### 2. 编译后端可执行文件

```bash
CGO_ENABLED=0 go build \
  -trimpath \
  -tags=ext_upload_keep_size \
  -ldflags="-s -w -buildid= -X github.com/cloudreve/Cloudreve/v4/application/constants.BackendVersion=4.3.0 -X github.com/cloudreve/Cloudreve/v4/application/constants.LastCommit=1cdccf5" \
  -o pagenest-drive \
  .
```

### 3. 运行

```bash
./pagenest-drive
```

容器部署示例可参考 [`Dockerfile`](Dockerfile) 与 [`docker-compose.yml`](docker-compose.yml)。

## 技术栈

- **后端**：Go、Gin、Ent
- **前端**：React、TypeScript、Redux Toolkit、Material UI、Vite

## 许可证与致谢

- 本项目基于 [Cloudreve](https://github.com/cloudreve/Cloudreve) v4.3.0 派生，遵循 **GNU General Public License v3.0** 协议，详见 [`LICENSE`](LICENSE)。
- `internal/sqlitecompat` 基于 `modernc.org/sqlite` v1.30.0 顶层驱动窄改，遵循 **BSD 3-Clause** 协议，详见 [`internal/sqlitecompat/LICENSE`](internal/sqlitecompat/LICENSE)。
