import { grey } from "@mui/material/colors";
import { heicTo, isHeic } from "heic-to";
import React, { useEffect } from "react";
import { getFileEntityUrl, getFileInfo } from "../../../../api/api.ts";
import { EntityType, FileResponse, Metadata } from "../../../../api/explorer.ts";
import { useAppDispatch } from "../../../../redux/hooks.ts";
import { getFileLinkedUri } from "../../../../util";
import { LRUCache } from "../../../../util/lru.ts";
import FacebookCircularProgress from "../../../Common/CircularProgress.tsx";
import useMountedRef from "./hooks/useMountedRef";
import { createLivePhotoState, LivePhotoPlaybackState, toggleLivePhotoPlayback } from "./livePhotoLogic.ts";
import "./Photo.less";
import type { BrokenElementParams } from "./types";

export interface IPhotoLoadedParams {
  loaded?: boolean;
  naturalWidth?: number;
  naturalHeight?: number;
  broken?: boolean;
}

export interface IPhotoProps extends React.HTMLAttributes<HTMLElement> {
  file: FileResponse;
  version?: string;
  loaded: boolean;
  broken: boolean;
  onPhotoLoad: (params: IPhotoLoadedParams) => void;
  loadingElement?: JSX.Element;
  brokenElement?: JSX.Element | ((photoProps: BrokenElementParams) => JSX.Element);
}

// Global LRU cache for HEIC conversions (capacity: 50 images)
const heicConversionCache = new LRUCache<string, string>(50);

export default function Photo({
  file,
  version,
  loaded,
  broken,
  className,
  onPhotoLoad,
  loadingElement,
  brokenElement,
  ...restProps
}: IPhotoProps) {
  const mountedRef = useMountedRef();
  const dispatch = useAppDispatch();
  const [imageSrc, setImageSrc] = React.useState<string | undefined>(undefined);
  const [livePhoto, setLivePhoto] = React.useState<LivePhotoPlaybackState>(() => createLivePhotoState(null));
  const videoRef = React.useRef<HTMLVideoElement | null>(null);

  const isHeicFile = (fileName: string): boolean => {
    const extension = fileName.toLowerCase().split(".").pop();
    return extension === "heic" || extension === "heif";
  };

  const convertHeicToJpg = async (imageUrl: string, cacheKey: string): Promise<string> => {
    const cachedUrl = heicConversionCache.get(cacheKey);
    if (cachedUrl) {
      return cachedUrl;
    }

    try {
      const response = await fetch(imageUrl);
      const blob = await response.blob();
      const rawFile = new File([blob], "image", { type: blob.type });
      const isHeicBlob = await isHeic(rawFile);

      if (isHeicBlob) {
        const jpgBlob = await heicTo({
          blob: blob,
          type: "image/jpeg",
          quality: 1,
        });
        const convertedUrl = URL.createObjectURL(jpgBlob);
        heicConversionCache.set(cacheKey, convertedUrl);
        return convertedUrl;
      }

      heicConversionCache.set(cacheKey, imageUrl);
      return imageUrl;
    } catch (error) {
      console.error("Error converting HEIC to JPG:", error);
      throw error;
    }
  };

  useEffect(() => {
    dispatch(
      getFileEntityUrl({
        uris: [getFileLinkedUri(file)],
        entity: version,
      }),
    )
      .then(async (res) => {
        const originalUrl = res.urls[0].url;
        const cacheKey = `${file.id}-${version || "default"}`;

        if (isHeicFile(file.name)) {
          try {
            const convertedUrl = await convertHeicToJpg(originalUrl, cacheKey);
            if (mountedRef.current) {
              setImageSrc(convertedUrl);
            }
            if (file.metadata?.[Metadata.live_photo]) {
              loadLivePhoto(file);
            }
          } catch (error) {
            console.error("Failed to convert HEIC image:", error);
            if (mountedRef.current) {
              onPhotoLoad({
                broken: true,
              });
            }
          }
        } else {
          if (mountedRef.current) {
            setImageSrc(originalUrl);
          }
          if (file.metadata?.[Metadata.live_photo]) {
            loadLivePhoto(file);
          }
        }
      })
      .catch(() => {
        if (mountedRef.current) {
          onPhotoLoad({
            broken: true,
          });
        }
      });
  }, []);

  const loadLivePhoto = async (targetFile: FileResponse) => {
    if (!targetFile.metadata?.[Metadata.live_photo]) {
      return;
    }

    try {
      const fileExtended = await dispatch(
        getFileInfo(
          {
            uri: getFileLinkedUri(targetFile),
            extended: true,
          },
          true,
        ),
      );

      const livePhotoEntity = fileExtended?.extended_info?.entities?.find(
        (entity) => entity.type === EntityType.live_photo,
      );
      if (!livePhotoEntity?.id) {
        return;
      }

      const livePhotoEntityUrl = await dispatch(
        getFileEntityUrl({
          uris: [getFileLinkedUri(targetFile)],
          entity: livePhotoEntity.id,
        }),
      );

      const videoUrl = livePhotoEntityUrl?.urls?.[0]?.url;
      if (mountedRef.current && videoUrl) {
        setLivePhoto(createLivePhotoState(videoUrl));
      }
    } catch (e) {
      console.error("Failed to load live photo:", e);
    }
  };

  useEffect(() => {
    const videoEl = videoRef.current;
    if (!videoEl || !livePhoto.available) {
      return;
    }
    if (livePhoto.playing) {
      videoEl.currentTime = 0;
      const playPromise = videoEl.play();
      if (playPromise && typeof playPromise.catch === "function") {
        playPromise.catch(() => {
          if (mountedRef.current) {
            setLivePhoto((prev) => toggleLivePhotoPlayback(prev, false));
          }
        });
      }
    } else {
      videoEl.pause();
    }
  }, [livePhoto.available, livePhoto.playing, mountedRef]);

  function handleImageLoaded(e: React.SyntheticEvent<HTMLImageElement>) {
    const { naturalWidth, naturalHeight } = e.target as HTMLImageElement;
    if (mountedRef.current) {
      onPhotoLoad({
        loaded: true,
        naturalWidth,
        naturalHeight,
      });
    }
  }

  function handleImageBroken(e: React.SyntheticEvent<HTMLImageElement>) {
    console.log("handleImageBroken", e);
    if (mountedRef.current) {
      onPhotoLoad({
        broken: true,
      });
    }
  }

  const { onMouseDown, onTouchStart, style, ...rest } = restProps;
  const { width, height, ...restStyle } = style || {};

  const handleToggleLive = (e: React.MouseEvent) => {
    e.stopPropagation();
    setLivePhoto((prev) => toggleLivePhotoPlayback(prev));
  };

  if (file && !broken) {
    return (
      <>
        {imageSrc && (
          <div
            onMouseDown={onMouseDown}
            onTouchStart={onTouchStart}
            style={{ width, height, position: "relative" }}
          >
            <img
              id={file?.id ?? "photobox-img"}
              className={`PhotoView__Photo${className ? ` ${className}` : ""}`}
              src={imageSrc}
              draggable={false}
              onLoad={handleImageLoaded}
              onError={handleImageBroken}
              alt=""
              style={{
                width,
                height,
                opacity: livePhoto.playing ? 0 : 1,
                transition: "opacity 160ms ease",
                ...restStyle,
              }}
              {...rest}
            />
            {livePhoto.available && livePhoto.videoUrl && (
              <>
                <video
                  ref={videoRef}
                  src={livePhoto.videoUrl}
                  playsInline
                  muted
                  preload="metadata"
                  onEnded={() => setLivePhoto((prev) => toggleLivePhotoPlayback(prev, false))}
                  style={{
                    position: "absolute",
                    inset: 0,
                    width: "100%",
                    height: "100%",
                    objectFit: "contain",
                    opacity: livePhoto.playing ? 1 : 0,
                    pointerEvents: "none",
                    transition: "opacity 160ms ease",
                  }}
                />
                <button
                  type="button"
                  onMouseDown={(e) => e.stopPropagation()}
                  onClick={handleToggleLive}
                  onMouseEnter={() => setLivePhoto((prev) => toggleLivePhotoPlayback(prev, true))}
                  onMouseLeave={() => setLivePhoto((prev) => toggleLivePhotoPlayback(prev, false))}
                  aria-label={livePhoto.playing ? "Pause Live Photo" : "Play Live Photo"}
                  style={{
                    position: "absolute",
                    top: 12,
                    left: 12,
                    zIndex: 2,
                    display: "inline-flex",
                    alignItems: "center",
                    gap: 6,
                    padding: "4px 10px",
                    borderRadius: 999,
                    border: "1px solid rgba(255,255,255,0.35)",
                    background: livePhoto.playing ? "rgba(53, 88, 72, 0.88)" : "rgba(20, 24, 22, 0.65)",
                    color: "#fff",
                    fontSize: 12,
                    fontWeight: 600,
                    letterSpacing: "0.04em",
                    cursor: "pointer",
                    backdropFilter: "blur(6px)",
                  }}
                >
                  <span
                    style={{
                      width: 7,
                      height: 7,
                      borderRadius: "50%",
                      background: livePhoto.playing ? "#7CB096" : "#fff",
                    }}
                  />
                  LIVE
                </button>
              </>
            )}
          </div>
        )}
        {!loaded && (
          <FacebookCircularProgress
            sx={{ position: "relative", top: "-20px", left: "-20px" }}
            fgColor={"#fff"}
            bgColor={grey[800]}
          />
        )}
      </>
    );
  }

  if (brokenElement) {
    return (
      <span className="PhotoView__icon">
        {typeof brokenElement === "function" ? brokenElement({ src: imageSrc ?? "" }) : brokenElement}
      </span>
    );
  }

  return null;
}
