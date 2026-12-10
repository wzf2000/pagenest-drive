import {
  alpha,
  Box,
  Button,
  Chip,
  Container,
  Divider,
  IconButton,
  Paper,
  Skeleton,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import L from "leaflet";
import "leaflet/dist/leaflet.css";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router-dom";
import { MediaMapPointDTO, sendGetMediaMapPoints } from "../../../api/extMedia.ts";
import { setImageViewer } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { loadFileThumb } from "../../../redux/thunks/file.ts";
import { loadSiteConfig } from "../../../redux/thunks/site.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import TimeBadge from "../../Common/TimeBadge.tsx";
import { FileManagerIndex } from "../../FileManager/FileManager.tsx";
import { resolveLeafletTileSpec } from "../../FileManager/Sidebar/Map/leafletTileConfig.ts";
import Dismiss from "../../Icons/Dismiss.tsx";
import Eye from "../../Icons/Eye.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import Globe from "../../Icons/Globe.tsx";
import ImageOutlined from "../../Icons/ImageOutlined.tsx";
import ImageViewer from "../../Viewers/ImageViewer/ImageViewer.tsx";
import PageContainer from "../PageContainer.tsx";
import PageHeader from "../PageHeader.tsx";
import { clusterMapPoints, GeoClusterItem, mapPointToFileResponse } from "./geoClustering.ts";

const LEAFLET_PREFIX =
  '<a href="https://leafletjs.com" target="_blank" rel="noopener noreferrer" title="A JavaScript library for interactive maps">Leaflet</a>';

const ClusterPhotoCard = ({
  point,
  onOpenOriginal,
  onOpenFolder,
}: {
  point: MediaMapPointDTO;
  onOpenOriginal: (pt: MediaMapPointDTO) => void;
  onOpenFolder: (pt: MediaMapPointDTO) => void;
}) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const [thumbSrc, setThumbSrc] = useState<string | null>(null);
  const [loadingThumb, setLoadingThumb] = useState(true);

  useEffect(() => {
    let cancelled = false;
    setLoadingThumb(true);
    setThumbSrc(null);
    const fileStub = mapPointToFileResponse(point);
    dispatch(loadFileThumb(FileManagerIndex.main, fileStub))
      .then((src) => {
        if (!cancelled) {
          setThumbSrc(src);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoadingThumb(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [dispatch, point]);

  return (
    <Paper
      elevation={0}
      sx={{
        borderRadius: 1.5,
        border: `1px solid ${tokens.border}`,
        bgcolor: tokens.surfaceSubtle,
        overflow: "hidden",
      }}
    >
      <Box
        onClick={() => onOpenOriginal(point)}
        sx={{
          position: "relative",
          height: 148,
          bgcolor: tokens.canvas,
          cursor: "pointer",
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          overflow: "hidden",
          "&:hover .map-photo-hover": {
            opacity: 1,
          },
        }}
      >
        {loadingThumb ? (
          <Skeleton variant="rectangular" width="100%" height="100%" />
        ) : thumbSrc ? (
          <Box
            component="img"
            src={thumbSrc}
            alt={point.file_name}
            sx={{ width: "100%", height: "100%", objectFit: "cover", display: "block" }}
          />
        ) : (
          <ImageOutlined sx={{ fontSize: 36, color: "text.disabled" }} />
        )}
      </Box>
      <Box sx={{ p: 1.25 }}>
        <Typography variant="body2" fontWeight={600} noWrap title={point.file_name}>
          {point.file_name}
        </Typography>
        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" sx={{ mt: 0.4, fontVariantNumeric: "tabular-nums" }}>
          <Typography variant="caption" color="text.secondary">
            <TimeBadge variant="caption" datetime={point.taken_at || point.updated_at} />
          </Typography>
          <Typography variant="caption" color="text.secondary">
            · {sizeToString(point.size)}
          </Typography>
          {point.camera_model && (
            <Typography variant="caption" color="text.secondary" noWrap>
              · {point.camera_model}
            </Typography>
          )}
        </Stack>
        <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between" sx={{ mt: 0.75 }}>
          <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
            {point.lat.toFixed(4)}, {point.lng.toFixed(4)}
          </Typography>
          <Stack direction="row" spacing={0.5}>
            <Button
              size="small"
              variant="text"
              startIcon={<FolderOutlined sx={{ fontSize: 14 }} />}
              onClick={() => onOpenFolder(point)}
              sx={{ minWidth: 0, px: 0.75, py: 0.2, fontSize: "0.72rem", textTransform: "none" }}
            >
              {t("mediaMap.openFolder", { defaultValue: "Folder" })}
            </Button>
            <Button
              size="small"
              variant="outlined"
              startIcon={<Eye sx={{ fontSize: 14 }} />}
              onClick={() => onOpenOriginal(point)}
              sx={{ minWidth: 0, px: 0.9, py: 0.2, fontSize: "0.72rem", textTransform: "none" }}
            >
              {t("mediaMap.openOriginal", { defaultValue: "View Original" })}
            </Button>
          </Stack>
        </Stack>
      </Box>
    </Paper>
  );
};

const MediaMapPage = () => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("md"));
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const [searchParams, setSearchParams] = useSearchParams();

  const initialPath = searchParams.get("path") ?? "";
  const [scopeMode, setScopeMode] = useState<"all" | "folder">(initialPath ? "folder" : "all");
  const [points, setPoints] = useState<MediaMapPointDTO[]>([]);
  const [loading, setLoading] = useState(true);
  const [zoom, setZoom] = useState(3);
  const [selectedClusterId, setSelectedClusterId] = useState<string | null>(null);

  const mapProvider = useAppSelector((state) => state.siteConfig.explorer.config.map_provider);
  const googleTileType = useAppSelector((state) => state.siteConfig.explorer.config.google_map_tile_type);
  const tileSpec = useMemo(
    () => resolveLeafletTileSpec(mapProvider || "openstreetmap", googleTileType),
    [mapProvider, googleTileType],
  );

  const mapContainerRef = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<L.Map | null>(null);
  const clusterLayerRef = useRef<L.LayerGroup | null>(null);
  const fitDoneRef = useRef(false);

  useEffect(() => {
    void dispatch(loadSiteConfig("explorer"));
  }, [dispatch]);

  const loadPoints = useCallback(async () => {
    setLoading(true);
    try {
      const targetPath = scopeMode === "folder" && initialPath ? initialPath : undefined;
      const res = await dispatch(sendGetMediaMapPoints({ path: targetPath, zoom: 3 }));
      setPoints(res?.points ?? []);
      setSelectedClusterId(null);
      fitDoneRef.current = false;
    } catch {
      setPoints([]);
    } finally {
      setLoading(false);
    }
  }, [dispatch, initialPath, scopeMode]);

  useEffect(() => {
    void loadPoints();
  }, [loadPoints]);

  const clusters = useMemo(() => clusterMapPoints(points, zoom, 68), [points, zoom]);
  const selectedCluster = useMemo(
    () => clusters.find((c) => c.id === selectedClusterId) ?? null,
    [clusters, selectedClusterId],
  );

  // Initialize native Leaflet map once.
  useEffect(() => {
    const el = mapContainerRef.current;
    if (!el) return;

    const map = L.map(el, {
      center: [25, 105],
      zoom: 3,
      minZoom: 2,
      maxZoom: 19,
    });
    map.attributionControl.setPrefix(LEAFLET_PREFIX);

    if (tileSpec) {
      L.tileLayer(tileSpec.url, {
        attribution: tileSpec.attribution,
        ...(tileSpec.maxZoom ? { maxZoom: tileSpec.maxZoom } : {}),
        ...(tileSpec.subdomains ? { subdomains: tileSpec.subdomains } : {}),
      }).addTo(map);
    }

    const layer = L.layerGroup().addTo(map);
    mapRef.current = map;
    clusterLayerRef.current = layer;

    const onZoomEnd = () => {
      setZoom(map.getZoom());
    };
    map.on("zoomend", onZoomEnd);

    return () => {
      map.off("zoomend", onZoomEnd);
      map.remove();
      mapRef.current = null;
      clusterLayerRef.current = null;
    };
  }, [tileSpec]);

  // Fit bounds when points first load.
  useEffect(() => {
    const map = mapRef.current;
    if (!map || points.length === 0 || fitDoneRef.current) {
      return;
    }
    fitDoneRef.current = true;
    if (points.length === 1) {
      map.setView([points[0].lat, points[0].lng], 12);
    } else {
      const lngs = points.map((p) => p.lng);
      const lngSpan = Math.max(...lngs) - Math.min(...lngs);
      if (lngSpan > 180) {
        // Points span across hemispheres (e.g. trans-Pacific): center on the densest cluster instead of empty Atlantic ocean.
        const initialClusters = clusterMapPoints(points, 4, 68);
        const primary = [...initialClusters].sort((a, b) => b.count - a.count)[0];
        if (primary) {
          map.setView([primary.lat, primary.lng], isMobile ? 4 : 3);
        }
      } else {
        const latLngs = points.map((p) => L.latLng(p.lat, p.lng));
        const bounds = L.latLngBounds(latLngs);
        map.fitBounds(bounds.pad(0.18), { maxZoom: 13 });
      }
    }
    setZoom(map.getZoom());
  }, [points, isMobile]);

  // Keep map layout synced and keep the selected cluster centered after container resize (especially on mobile).
  useEffect(() => {
    const map = mapRef.current;
    if (!map) return;
    const timer = window.setTimeout(() => {
      map.invalidateSize({ pan: false });
      if (selectedCluster) {
        map.panTo([selectedCluster.lat, selectedCluster.lng], { animate: false });
      }
    }, 60);
    return () => window.clearTimeout(timer);
  }, [selectedCluster, isMobile]);

  // Re-render cluster bubbles whenever clusters or active selection change.
  useEffect(() => {
    const layer = clusterLayerRef.current;
    if (!layer) return;
    layer.clearLayers();

    for (const cluster of clusters) {
      const isSelected = cluster.id === selectedClusterId;
      const isMulti = cluster.count > 1;
      const size = isMulti ? Math.min(54, 34 + Math.floor(Math.log2(cluster.count) * 5)) : 28;
      const bg = isSelected ? tokens.primaryDark : tokens.primary;
      const ring = isSelected ? `0 0 0 4px ${alpha(tokens.primary, 0.35)}` : "0 2px 8px rgba(0,0,0,0.28)";

      const html = `
        <div style="
          width:${size}px;
          height:${size}px;
          border-radius:9999px;
          background:${bg};
          color:#ffffff;
          border:2px solid #ffffff;
          box-shadow:${ring};
          display:flex;
          align-items:center;
          justify-content:center;
          font-weight:700;
          font-size:${isMulti ? 13 : 11}px;
          font-variant-numeric:tabular-nums;
          cursor:pointer;
          transition:transform 120ms ease;
        ">${isMulti ? cluster.count : "●"}</div>
      `;

      const icon = L.divIcon({
        html,
        className: "pagenest-map-cluster-icon",
        iconSize: [size, size],
        iconAnchor: [size / 2, size / 2],
      });

      const marker = L.marker([cluster.lat, cluster.lng], { icon });
      marker.on("click", () => {
        setSelectedClusterId(cluster.id);
      });
      marker.addTo(layer);
    }
  }, [clusters, selectedClusterId, tokens.primary, tokens.primaryDark]);

  const handleOpenOriginal = useCallback(
    (pt: MediaMapPointDTO) => {
      const clusterItems = selectedCluster?.items ?? [pt];
      const fileList = clusterItems.map(mapPointToFileResponse);
      const targetFile = fileList.find((f) => f.id === pt.file_id) ?? mapPointToFileResponse(pt);
      dispatch(
        setImageViewer({
          open: true,
          index: 0,
          file: targetFile,
          exts: [],
          customFiles: fileList,
        }),
      );
    },
    [dispatch, selectedCluster],
  );

  const handleOpenFolder = useCallback(
    (pt: MediaMapPointDTO) => {
      navigate(`/home?path=${encodeURIComponent(pt.parent_uri)}`);
    },
    [navigate],
  );

  const handleZoomToCluster = useCallback((cluster: GeoClusterItem) => {
    const map = mapRef.current;
    if (!map) return;
    if (
      cluster.bounds.maxLat > cluster.bounds.minLat ||
      cluster.bounds.maxLng > cluster.bounds.minLng
    ) {
      map.fitBounds(
        L.latLngBounds(
          [cluster.bounds.minLat, cluster.bounds.minLng],
          [cluster.bounds.maxLat, cluster.bounds.maxLng],
        ).pad(0.25),
        { maxZoom: 16 },
      );
    } else {
      map.setView([cluster.lat, cluster.lng], Math.min(18, map.getZoom() + 3));
    }
  }, []);

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("mediaMap.pageTitle", { defaultValue: "Photo Map Footprint" })}
          loading={loading}
          onRefresh={() => void loadPoints()}
          secondaryAction={
            <Button
              size="small"
              variant="outlined"
              onClick={() => navigate(initialPath ? `/home?path=${encodeURIComponent(initialPath)}` : "/home")}
              sx={{ textTransform: "none" }}
            >
              {t("mediaMap.backToFiles", { defaultValue: "Back to Files" })}
            </Button>
          }
        />
        <Typography variant="body2" color="text.secondary" sx={{ mt: -2, mb: 2, maxWidth: 680 }}>
          {t("mediaMap.pageSubtitle", {
            defaultValue: "Explore photos with GPS EXIF coordinates clustered by map zoom level.",
          })}
        </Typography>

        <Stack
          direction="row"
          spacing={1}
          alignItems="center"
          flexWrap="wrap"
          useFlexGap
          sx={{ mb: 1.5 }}
        >
          <Chip
            size="small"
            icon={<Globe fontSize="small" />}
            label={t("mediaMap.gpsPhotosCount", {
              count: points.length,
              defaultValue: "{{count}} GPS photos",
            })}
            variant="outlined"
            sx={{ fontVariantNumeric: "tabular-nums" }}
          />
          <Chip
            size="small"
            label={t("mediaMap.clusterCount", {
              count: clusters.length,
              zoom,
              defaultValue: "{{count}} clusters · Zoom {{zoom}}",
            })}
            variant="outlined"
            sx={{ fontVariantNumeric: "tabular-nums" }}
          />
          {initialPath && (
            <ToggleButtonGroup
              size="small"
              exclusive
              value={scopeMode}
              onChange={(_e, val) => {
                if (val) {
                  setScopeMode(val);
                  if (val === "all") {
                    setSearchParams({});
                  }
                }
              }}
            >
              <ToggleButton value="folder" sx={{ textTransform: "none", py: 0.25 }}>
                {t("mediaMap.scopeFolder", { defaultValue: "Current Folder" })}
              </ToggleButton>
              <ToggleButton value="all" sx={{ textTransform: "none", py: 0.25 }}>
                {t("mediaMap.scopeAll", { defaultValue: "All Photos" })}
              </ToggleButton>
            </ToggleButtonGroup>
          )}
        </Stack>

      <Box
        sx={{
          display: "flex",
          flexDirection: isMobile ? "column" : "row",
          gap: 1.5,
          height: { xs: "calc(100vh - 300px)", md: "calc(100vh - 290px)" },
          minHeight: { xs: 360, md: 420 },
        }}
      >
        <Paper
          elevation={0}
          sx={{
            position: "relative",
            flexGrow: 1,
            minWidth: 0,
            minHeight: isMobile && selectedCluster ? 260 : 380,
            borderRadius: 2,
            border: `1px solid ${tokens.border}`,
            overflow: "hidden",
            bgcolor: tokens.surface,
            "& .leaflet-container": {
              bgcolor: theme.palette.mode === "dark" ? tokens.canvas : tokens.surfaceSubtle,
            },
            ...(theme.palette.mode === "dark" && {
              "& .leaflet-tile-pane": {
                filter: "brightness(0.75) contrast(1.06) saturate(0.85)",
              },
              "& .leaflet-bar": {
                border: `1px solid ${tokens.borderStrong}`,
                boxShadow: "none",
              },
              "& .leaflet-bar a, & .leaflet-bar a:visited": {
                bgcolor: tokens.surfaceSubtle,
                color: tokens.textPrimary,
                borderBottomColor: tokens.border,
              },
              "& .leaflet-bar a:hover": {
                bgcolor: tokens.surface,
              },
              "& .leaflet-bar a.leaflet-disabled": {
                bgcolor: tokens.surface,
                color: tokens.textDisabled,
              },
              "& .leaflet-control-attribution": {
                bgcolor: alpha(tokens.surface, 0.88),
                color: tokens.textSecondary,
                "& a": {
                  color: tokens.primaryLight,
                },
              },
            }),
          }}
        >
          <Box ref={mapContainerRef} sx={{ width: "100%", height: "100%" }} />
          {!loading && points.length === 0 && (
            <Box
              sx={{
                position: "absolute",
                inset: 0,
                display: "flex",
                flexDirection: "column",
                alignItems: "center",
                justifyContent: "center",
                p: 3,
                textAlign: "center",
                bgcolor: alpha(tokens.surface, 0.88),
                zIndex: 500,
              }}
            >
              <Globe sx={{ fontSize: 40, color: "text.secondary", mb: 1 }} />
              <Typography variant="subtitle1" fontWeight={600}>
                {t("mediaMap.emptyTitle", { defaultValue: "No geotagged photos found" })}
              </Typography>
              <Typography variant="body2" color="text.secondary" sx={{ maxWidth: 420, mt: 0.5 }}>
                {t("mediaMap.emptyHint", {
                  defaultValue: "Photos containing EXIF GPS latitude/longitude metadata will appear as interactive map clusters here.",
                })}
              </Typography>
            </Box>
          )}
        </Paper>

        {selectedCluster && (
          <Paper
            elevation={0}
            sx={{
              width: isMobile ? "100%" : 340,
              maxHeight: isMobile ? 320 : "100%",
              flexShrink: 0,
              borderRadius: 2,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
              display: "flex",
              flexDirection: "column",
              overflow: "hidden",
            }}
          >
            <Stack
              direction="row"
              alignItems="center"
              justifyContent="space-between"
              sx={{ px: 1.5, py: 1 }}
            >
              <Box>
                <Typography variant="subtitle2" fontWeight={700}>
                  {t("mediaMap.clusterTitle", {
                    count: selectedCluster.count,
                    defaultValue: "{{count}} photo(s) at this location",
                  })}
                </Typography>
                <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                  {selectedCluster.lat.toFixed(4)}, {selectedCluster.lng.toFixed(4)}
                </Typography>
              </Box>
              <Stack direction="row" spacing={0.5} alignItems="center">
                {selectedCluster.count > 1 && (
                  <Button
                    size="small"
                    variant="text"
                    onClick={() => handleZoomToCluster(selectedCluster)}
                    sx={{ minWidth: 0, px: 0.75, fontSize: "0.75rem", textTransform: "none" }}
                  >
                    {t("mediaMap.zoomHere", { defaultValue: "Zoom in" })}
                  </Button>
                )}
                <IconButton size="small" onClick={() => setSelectedClusterId(null)}>
                  <Dismiss fontSize="small" />
                </IconButton>
              </Stack>
            </Stack>
            <Divider />
            <Stack spacing={1.25} sx={{ p: 1.25, overflowY: "auto", flexGrow: 1 }}>
              {selectedCluster.items.map((pt) => (
                <ClusterPhotoCard
                  key={pt.file_id}
                  point={pt}
                  onOpenOriginal={handleOpenOriginal}
                  onOpenFolder={handleOpenFolder}
                />
              ))}
            </Stack>
          </Paper>
        )}
      </Box>
      </Container>
      <ImageViewer />
    </PageContainer>
  );
};

export default MediaMapPage;
