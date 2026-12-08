// HTML pattern matches the entire value and uses the v flag, so escape the hyphen inside the class.
export const ossSigningRegionPattern = String.raw`\s*[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?\s*`;
