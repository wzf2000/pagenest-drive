#!/usr/bin/env python3
"""Render structured PageNest-style GitHub Release notes from CHANGELOG.md."""

import argparse
import pathlib
import re
import sys


def extract_changelog_section(changelog_text: str, tag: str) -> str:
    version = tag.lstrip("v")
    pattern = re.compile(
        rf"^##\s+\[?v?{re.escape(version)}\]?[^\n]*\n(.*?)(?=^##\s+|\Z)",
        re.MULTILINE | re.DOTALL,
    )
    match = pattern.search(changelog_text)
    if not match:
        return f"- 发布 PageNest Drive {version}。"
    body = match.group(1).strip()
    return body or f"- 发布 PageNest Drive {version}。"


def render_notes(tag: str, commit: str, repo: str, changelog_text: str) -> str:
    version = tag.lstrip("v")
    short_sha = commit[:12]
    updates = extract_changelog_section(changelog_text, tag)
    repo_url = f"https://github.com/{repo}"
    dl_base = f"{repo_url}/releases/download/{tag}"
    blob_base = f"{repo_url}/blob/{commit}"
    image_ref = f"ghcr.io/{repo.lower()}:{version}"

    return f"""PageNest Drive **{version}**。面向个人与小团队的自托管现代文件与知识工作台（基于 Cloudreve 4.3.0 社区版 GPLv3 衍生，已移除商业付费墙占位）。

## 本版更新

{updates}

## 下载与安装

### Docker 镜像（推荐，支持 `linux/amd64` 与 `linux/arm64`）

```bash
docker pull {image_ref}
```

完整编排模板见 [docker-compose.yml]({blob_base}/docker-compose.yml)。

### 预编译二进制包

**PageNest Drive 服务端（单文件内置前端资源）：**

- [Linux x86_64 (`pagenest-drive_{tag}_linux_amd64.tar.gz`)]({dl_base}/pagenest-drive_{tag}_linux_amd64.tar.gz)
- [Linux ARM64 (`pagenest-drive_{tag}_linux_arm64.tar.gz`)]({dl_base}/pagenest-drive_{tag}_linux_arm64.tar.gz)
- [macOS Apple Silicon (`pagenest-drive_{tag}_darwin_arm64.tar.gz`)]({dl_base}/pagenest-drive_{tag}_darwin_arm64.tar.gz)
- [Windows x86_64 (`pagenest-drive_{tag}_windows_amd64.zip`)]({dl_base}/pagenest-drive_{tag}_windows_amd64.zip)

**`pagenest-cli` 命令行客户端：**

- [Linux x86_64]({dl_base}/pagenest-cli_{tag}_linux_amd64.tar.gz) · [Linux ARM64]({dl_base}/pagenest-cli_{tag}_linux_arm64.tar.gz) · [macOS Apple Silicon]({dl_base}/pagenest-cli_{tag}_darwin_arm64.tar.gz) · [macOS Intel]({dl_base}/pagenest-cli_{tag}_darwin_amd64.tar.gz) · [Windows x86_64]({dl_base}/pagenest-cli_{tag}_windows_amd64.zip)

页面底部自动生成的 `Source code` 是源码归档，不含预构建前端产物与可执行文件；直接部署请使用上方对应平台的预编译包或拉取 GHCR 镜像，并核对 SHA-256 校验值。

[中文说明]({blob_base}/README_zh-CN.md) · [CLI 使用指南]({blob_base}/docs/CLI.md) · [SHA-256 校验文件]({dl_base}/checksums.txt)

## 部署与升级说明

- 首次启动默认使用 SQLite（生产推荐 PostgreSQL 16 或 MariaDB 11.4+ 搭配 Redis），数据目录建议持久化挂载至 `/pagenest-drive/data`。
- 升级前请先备份数据库、配置文件与本地存储目录；扩展表与索引采用幂等增量迁移，可选功能（OIDC、Webhook、Prometheus `/metrics` 等）默认需显式配置后启用，不会自动改动外部服务。

## 验证与源码

发行流程通过仓库 CI 的许可证与依赖检查、前端单元测试与 Vite 生产构建、后端 `go vet` 与 `-race` 并发测试，以及多平台二进制与多架构容器镜像构建校验。上述检查不等同于所有反向代理、对象存储或数据库组合的实机验收；公开发行不会自动部署线上站点。

开源许可：`GPL-3.0-only`（第三方组件与上游归属见 [NOTICE]({blob_base}/NOTICE)）。

[固定源码提交 `{short_sha}`]({repo_url}/commit/{commit}) · [完整更新记录]({blob_base}/CHANGELOG.md)
"""


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--tag", required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--repo", required=True)
    parser.add_argument("--changelog", default="CHANGELOG.md")
    parser.add_argument("--output", required=True)
    args = parser.parse_args()

    changelog_text = pathlib.Path(args.changelog).read_text(encoding="utf-8")
    notes = render_notes(args.tag, args.commit, args.repo, changelog_text)
    out = pathlib.Path(args.output)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(notes, encoding="utf-8")
    return 0


if __name__ == "__main__":
    sys.exit(main())
