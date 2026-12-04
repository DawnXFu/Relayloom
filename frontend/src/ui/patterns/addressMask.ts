/**
 * Masks sensitive path segments, query parameters, and credentials in a URL or
 * token string while preserving enough prefix/host context for recognition.
 */
export function maskAddress(raw: string): string {
  const value = raw.trim();
  if (!value) return '';
  try {
    const url = new URL(value);
    const hostPart = url.host;
    const maskedAuth = url.username || url.password ? '••••@' : '';
    const segments = url.pathname.split('/').filter(Boolean);
    const maskedPath = segments.length > 0
      ? `/${segments.length > 1 ? `${segments[0]}/••••` : '••••'}`
      : '';
    const maskedQuery = url.search ? '?••••' : '';
    return `${url.protocol}//${maskedAuth}${hostPart}${maskedPath}${maskedQuery}`;
  } catch {
    if (value.length <= 8) return '••••';
    return `${value.slice(0, 4)}••••${value.slice(-4)}`;
  }
}
