export type MobileNavTab = "files" | "library" | "search" | "spaces" | "more";

/**
 * Resolves the active mobile bottom-navigation tab from the current router pathname.
 */
export function resolveMobileNavTab(pathname: string): MobileNavTab {
  const clean = (pathname || "/").toLowerCase();
  if (clean.startsWith("/spaces")) {
    return "spaces";
  }
  if (clean.startsWith("/smart-views") || clean.startsWith("/duplicates") || clean.startsWith("/storage-insights")) {
    return "library";
  }
  if (clean.startsWith("/home") || clean === "/") {
    return "files";
  }
  return "more";
}

export function shouldShowMobileBottomNav(isMobile: boolean, isDashboard: boolean, isLoggedIn: boolean): boolean {
  return Boolean(isMobile && !isDashboard && isLoggedIn);
}
