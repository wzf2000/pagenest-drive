export interface TileLayerSpec {
  url: string;
  attribution: string;
  maxZoom?: number;
  subdomains?: string[];
}

export function resolveLeafletTileSpec(mapProvider?: string, googleTileType?: string): TileLayerSpec | null {
  if (mapProvider === "openstreetmap") {
    return {
      url: "https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png",
      attribution: '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors',
    };
  }
  if (mapProvider === "google") {
    let url = "https://{s}.google.com/vt/lyrs=m&x={x}&y={y}&z={z}";
    if (googleTileType === "terrain") {
      url = "https://{s}.google.com/vt/lyrs=p&x={x}&y={y}&z={z}";
    } else if (googleTileType === "satellite") {
      url = "https://{s}.google.com/vt/lyrs=s,h&x={x}&y={y}&z={z}";
    }
    return {
      url,
      attribution: "Google Maps",
      maxZoom: 20,
      subdomains: ["mt0", "mt1", "mt2", "mt3"],
    };
  }
  return null;
}
