import { baseHref } from './pathHelper';

const ADDONS_PATH = 'addons/';
// Decoding repeatedly is quadratic in the length, so longer add-on paths are refused.
const MAX_ADDON_PATH_LENGTH = 2048;

/**
 * A returnUrl may only lead back to the Portainer app or to an add-on. Any
 * other same-origin path, such as /api/, can serve content Portainer doesn't
 * control, and following it carries the user's session there.
 */
export function isValidReturnUrl(
  url: string,
  origin = window.location.origin,
  basePath = baseHref()
): boolean {
  if (!url) return false;
  try {
    const appUrl = new URL(basePath, origin);
    const target = new URL(url, appUrl);
    if (target.origin !== origin) {
      return false;
    }

    const appPath = withTrailingSlash(appUrl.pathname);
    return (
      withTrailingSlash(target.pathname) === appPath ||
      isAddonPath(target.pathname, appPath)
    );
  } catch {
    return false;
  }
}

/** True when `url` differs from `currentUrl` at most by its hash. */
export function isSameDocumentUrl(
  url: string,
  currentUrl = window.location.href
): boolean {
  try {
    const target = new URL(url, currentUrl);
    const current = new URL(currentUrl);
    return (
      target.origin === current.origin &&
      target.pathname === current.pathname &&
      target.search === current.search
    );
  } catch {
    return false;
  }
}

function withTrailingSlash(pathname: string): string {
  return pathname.endsWith('/') ? pathname : `${pathname}/`;
}

// A reverse proxy in front of Portainer may decode the path, even more than
// once, so a '..' segment or backslash hidden by encoding must not get through.
function isAddonPath(pathname: string, appPath: string): boolean {
  if (
    !pathname.startsWith(appPath + ADDONS_PATH) ||
    pathname.length > MAX_ADDON_PATH_LENGTH
  ) {
    return false;
  }

  const decoded = decodeFully(pathname);
  return (
    decoded !== null &&
    !decoded.includes('\\') &&
    !decoded.split('/').some((segment) => segment.startsWith('..'))
  );
}

function decodeFully(value: string): string | null {
  let previous: string;
  let current = value;
  do {
    previous = current;
    try {
      current = decodeURIComponent(previous);
    } catch {
      return null;
    }
  } while (current !== previous);

  return current;
}
