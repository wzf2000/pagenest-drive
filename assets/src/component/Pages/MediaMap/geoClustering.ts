import type { FileResponse } from "../../../api/explorer.ts";
import type { MediaMapPointDTO } from "../../../api/extMedia.ts";

export interface GeoClusterItem {
  id: string;
  lat: number;
  lng: number;
  count: number;
  items: MediaMapPointDTO[];
  bounds: {
    minLat: number;
    maxLat: number;
    minLng: number;
    maxLng: number;
  };
}

export function projectLatLngToWorldPx(
  lat: number,
  lng: number,
  worldSize: number,
): { x: number; y: number } {
  const clampedLat = Math.max(-85.05112878, Math.min(85.05112878, lat));
  const x = ((lng + 180) / 360) * worldSize;
  const sinLat = Math.sin((clampedLat * Math.PI) / 180);
  const y = (0.5 - Math.log((1 + sinLat) / (1 - sinLat)) / (4 * Math.PI)) * worldSize;
  return { x, y };
}

/**
 * Pure JavaScript Web Mercator pixel-grid clustering for GPS media points at a given Leaflet zoom level.
 */
export function clusterMapPoints(
  points: MediaMapPointDTO[],
  zoom: number,
  cellSizePx = 68,
): GeoClusterItem[] {
  if (!points || points.length === 0) {
    return [];
  }
  const safeZoom = Math.max(0, Math.min(20, Math.round(Number.isFinite(zoom) ? zoom : 3)));
  const safeCell = cellSizePx > 0 ? cellSizePx : 68;
  const worldSize = 256 * Math.pow(2, safeZoom);

  interface Acc {
    id: string;
    latSum: number;
    lngSum: number;
    items: MediaMapPointDTO[];
    minLat: number;
    maxLat: number;
    minLng: number;
    maxLng: number;
  }

  const cells = new Map<string, Acc>();
  const order: string[] = [];

  for (const pt of points) {
    if (!Number.isFinite(pt.lat) || !Number.isFinite(pt.lng)) {
      continue;
    }
    const { x, y } = projectLatLngToWorldPx(pt.lat, pt.lng, worldSize);
    const gx = Math.floor(x / safeCell);
    const gy = Math.floor(y / safeCell);
    const key = `${safeZoom}:${gx}:${gy}`;
    let acc = cells.get(key);
    if (!acc) {
      acc = {
        id: key,
        latSum: 0,
        lngSum: 0,
        items: [],
        minLat: pt.lat,
        maxLat: pt.lat,
        minLng: pt.lng,
        maxLng: pt.lng,
      };
      cells.set(key, acc);
      order.push(key);
    }
    acc.latSum += pt.lat;
    acc.lngSum += pt.lng;
    acc.items.push(pt);
    if (pt.lat < acc.minLat) acc.minLat = pt.lat;
    if (pt.lat > acc.maxLat) acc.maxLat = pt.lat;
    if (pt.lng < acc.minLng) acc.minLng = pt.lng;
    if (pt.lng > acc.maxLng) acc.maxLng = pt.lng;
  }

  return order.map((key) => {
    const acc = cells.get(key)!;
    const count = acc.items.length;
    return {
      id: acc.id,
      lat: acc.latSum / count,
      lng: acc.lngSum / count,
      count,
      items: acc.items,
      bounds: {
        minLat: acc.minLat,
        maxLat: acc.maxLat,
        minLng: acc.minLng,
        maxLng: acc.maxLng,
      },
    };
  });
}

/**
 * Converts a MediaMapPointDTO into a FileResponse shape compatible with loadFileThumb and ImageViewer Lightbox.
 */
export function mapPointToFileResponse(pt: MediaMapPointDTO): FileResponse {
  const meta: Record<string, string> = {
    "exif:latitude": String(pt.lat),
    "exif:longitude": String(pt.lng),
  };
  if (pt.taken_at) meta["exif:taken_at"] = pt.taken_at;
  if (pt.camera_model) meta["exif:camera_model"] = pt.camera_model;
  if (pt.width) meta["exif:x"] = String(pt.width);
  if (pt.height) meta["exif:y"] = String(pt.height);

  return {
    type: 0,
    id: pt.file_id,
    name: pt.file_name,
    created_at: pt.taken_at || pt.updated_at,
    updated_at: pt.updated_at,
    size: pt.size,
    metadata: meta,
    path: pt.file_uri,
    owned: true,
    primary_entity: pt.primary_entity,
  };
}
