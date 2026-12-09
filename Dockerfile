FROM alpine:3.21 AS base

LABEL org.opencontainers.image.title="PageNest Drive" \
      org.opencontainers.image.description="Self-hosted modern file and knowledge workbench derived from Cloudreve 4.3.0 (GPLv3)" \
      org.opencontainers.image.source="https://github.com/wzf2000/pagenest-drive" \
      org.opencontainers.image.licenses="GPL-3.0-only"

WORKDIR /pagenest-drive

RUN apk add --no-cache \
      ca-certificates tzdata vips-tools ffmpeg libreoffice aria2 supervisor \
      font-noto font-noto-cjk libheif libraw-tools \
    && mkdir -p ./data/temp/aria2 \
    && chmod -R 755 ./data/temp/aria2

ENV TZ=UTC \
    CR_ENABLE_ARIA2=1 \
    CR_SETTING_DEFAULT_thumb_ffmpeg_enabled=1 \
    CR_SETTING_DEFAULT_thumb_vips_enabled=1 \
    CR_SETTING_DEFAULT_thumb_libreoffice_enabled=1 \
    CR_SETTING_DEFAULT_media_meta_ffprobe=1 \
    CR_SETTING_DEFAULT_thumb_libraw_enabled=1

COPY .build/aria2.supervisor.conf .build/entrypoint.sh ./
RUN chmod +x ./entrypoint.sh

EXPOSE 5212 443

VOLUME ["/pagenest-drive/data"]

ENTRYPOINT ["sh", "./entrypoint.sh"]

# Multi-arch CI release stage (invoked with --target release)
FROM base AS release
ARG TARGETOS=linux
ARG TARGETARCH=amd64
COPY dist/docker/${TARGETOS}_${TARGETARCH}/pagenest-drive ./pagenest-drive
RUN chmod +x ./pagenest-drive

# Default local build stage (expects ./pagenest-drive in build context)
FROM base AS local
COPY pagenest-drive ./pagenest-drive
RUN chmod +x ./pagenest-drive
