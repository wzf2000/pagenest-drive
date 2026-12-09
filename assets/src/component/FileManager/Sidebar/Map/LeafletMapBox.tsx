import { Box, useTheme } from "@mui/material";
import L from "leaflet";
import "leaflet/dist/leaflet.css";
import { useEffect, useMemo, useRef } from "react";
import { MapLoaderProps } from "./MapLoader.tsx";
import { resolveLeafletTileSpec } from "./leafletTileConfig.ts";

// @ts-ignore
delete L.Icon.Default.prototype._getIconUrl;

L.Icon.Default.mergeOptions({
  iconUrl: "/static/img/marker-icon.png",
  iconRetinaUrl: "/static/img/marker-icon-2x.png",
  shadowUrl: "/static/img/marker-shadow.png",
});

const LEAFLET_PREFIX =
  '<a href="https://leafletjs.com" target="_blank" rel="noopener noreferrer" title="A JavaScript library for interactive maps">Leaflet</a>';

const LeafletMapBox = ({ center, height, mapProvider, googleTileType, sx, ...rest }: MapLoaderProps) => {
  const theme = useTheme();
  const containerRef = useRef<HTMLDivElement | null>(null);
  const tileSpec = useMemo(() => resolveLeafletTileSpec(mapProvider, googleTileType), [mapProvider, googleTileType]);
  const lat = center[0];
  const lng = center[1];

  useEffect(() => {
    const el = containerRef.current;
    if (!el) {
      return;
    }

    const map = L.map(el, {
      center: [lat, lng],
      zoom: 13,
    });
    map.attributionControl.setPrefix(LEAFLET_PREFIX);

    if (tileSpec) {
      L.tileLayer(tileSpec.url, {
        attribution: tileSpec.attribution,
        ...(tileSpec.maxZoom ? { maxZoom: tileSpec.maxZoom } : {}),
        ...(tileSpec.subdomains ? { subdomains: tileSpec.subdomains } : {}),
      }).addTo(map);
    }

    L.marker([lat, lng]).addTo(map);

    return () => {
      map.remove();
    };
  }, [lat, lng, tileSpec]);

  return (
    <Box
      sx={{
        width: "100%",
        height: height,
        borderRadius: theme.shape.borderRadius / 8,
        overflow: "hidden",
        ...sx,
      }}
      {...rest}
    >
      <Box
        ref={containerRef}
        sx={{
          width: "100%",
          height: "100%",
          borderRadius: `${theme.shape.borderRadius}px`,
        }}
      />
    </Box>
  );
};

export default LeafletMapBox;
