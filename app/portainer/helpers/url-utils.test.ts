import { isSameDocumentUrl, isValidReturnUrl } from './url-utils';

describe('isValidReturnUrl', () => {
  const origin = 'http://localhost:9000';

  it('returns false for empty string', () => {
    expect(isValidReturnUrl('', origin)).toBe(false);
  });

  it('returns false for cross-origin URLs', () => {
    expect(isValidReturnUrl('https://evil.com', origin)).toBe(false);
    expect(isValidReturnUrl('http://evil.com/path', origin)).toBe(false);
    expect(isValidReturnUrl('//evil.com', origin)).toBe(false);
    expect(isValidReturnUrl('javascript:alert(1)', origin)).toBe(false);
  });

  it('rejects backslash / mixed slash-backslash authority tricks', () => {
    // Browsers (WHATWG URL) treat backslashes as forward slashes in the
    // authority, so these all resolve to evil.com and must be rejected.
    expect(isValidReturnUrl('/\\evil.com', origin)).toBe(false);
    expect(isValidReturnUrl('\\/evil.com', origin)).toBe(false);
    expect(isValidReturnUrl('\\\\evil.com', origin)).toBe(false);
    expect(isValidReturnUrl('/\\/evil.com', origin)).toBe(false);
    expect(isValidReturnUrl('https:\\\\evil.com', origin)).toBe(false);
  });

  it('rejects paths outside the app disguised with percent-encoding or a backslash', () => {
    expect(isValidReturnUrl('%2f%2fevil.com', origin)).toBe(false);
    expect(isValidReturnUrl('/%2f%2fevil.com', origin)).toBe(false);
    expect(isValidReturnUrl('\\evil.com', origin)).toBe(false);
  });

  it('accepts Portainer routes', () => {
    expect(isValidReturnUrl('#!/home', origin)).toBe(true);
    expect(isValidReturnUrl('#!/environments/1/docker/dashboard', origin)).toBe(
      true
    );
    expect(isValidReturnUrl('/#!/registries', origin)).toBe(true);
    expect(
      isValidReturnUrl('/?redirect=https://example.com#!/home', origin)
    ).toBe(true);
    expect(isValidReturnUrl('http://localhost:9000/#!/home', origin)).toBe(
      true
    );
  });

  it('accepts add-on deep links', () => {
    expect(isValidReturnUrl('/addons/portainer-run', origin)).toBe(true);
    expect(
      isValidReturnUrl('/addons/portal-template/page?foo=bar#section', origin)
    ).toBe(true);
    expect(
      isValidReturnUrl('http://localhost:9000/addons/portainer-run/', origin)
    ).toBe(true);
  });

  it('accepts add-on deep links with an encoded slash inside a segment', () => {
    expect(
      isValidReturnUrl(
        '/addons/portainer-ops/registries/library%2Fnginx',
        origin
      )
    ).toBe(true);
    expect(
      isValidReturnUrl(
        '/addons/portainer-ops/registries/library%2fnginx',
        origin
      )
    ).toBe(true);
  });

  // A reverse proxy in front of Portainer may decode the path, even more than
  // once, and normalise what it finds.
  it.each([
    '/addons/..%2fapi/users',
    '/addons/..%2Fapi/users',
    '/addons/..%5capi/users',
    '/addons/..%5Capi/users',
    '/addons/..%252fapi/users',
    '/addons/%252e%252e/api/users',
    '/addons/..;/api/users',
    '/addons/portainer-run/%5c',
    '/addons/%E0%A4%A',
  ])('rejects the add-on path %s, which can climb out of addons/', (url) => {
    expect(isValidReturnUrl(url, origin)).toBe(false);
  });

  it('rejects an add-on path too long to decode quickly', () => {
    expect(
      isValidReturnUrl(`/addons/portainer-run/${'a'.repeat(2048)}`, origin)
    ).toBe(false);
  });

  it('rejects the Kubernetes proxy subresources that serve workload content', () => {
    expect(
      isValidReturnUrl(
        '/api/endpoints/1/kubernetes/api/v1/namespaces/default/services/http:web:80/proxy/',
        origin
      )
    ).toBe(false);
    expect(
      isValidReturnUrl(
        '/api/endpoints/1/kubernetes/api/v1/namespaces/default/pods/web-0/proxy/',
        origin
      )
    ).toBe(false);
    expect(
      isValidReturnUrl(
        '/api/endpoints/1/kubernetes/api/v1/nodes/node-1/proxy/',
        origin
      )
    ).toBe(false);
  });

  it('rejects api paths however they are spelled', () => {
    expect(isValidReturnUrl('/api/users', origin)).toBe(false);
    expect(isValidReturnUrl('http://localhost:9000/api/users', origin)).toBe(
      false
    );
    // The server decodes %61 to "a" before routing.
    expect(isValidReturnUrl('/%61pi/users', origin)).toBe(false);
    expect(isValidReturnUrl('/./api/users', origin)).toBe(false);
    expect(isValidReturnUrl('/addons/../api/users', origin)).toBe(false);
    expect(isValidReturnUrl('/addons/%2e%2e/api/users', origin)).toBe(false);
  });

  it('rejects other same-origin paths', () => {
    expect(isValidReturnUrl('/home', origin)).toBe(false);
    expect(isValidReturnUrl('/run/page?foo=bar#section', origin)).toBe(false);
    expect(isValidReturnUrl('/storybook/', origin)).toBe(false);
    expect(isValidReturnUrl('/addonsfoo/page', origin)).toBe(false);
  });

  it('resolves Portainer routes and add-ons against the base path', () => {
    const basePath = '/portainer/';

    expect(isValidReturnUrl('#!/home', origin, basePath)).toBe(true);
    expect(isValidReturnUrl('/portainer/#!/home', origin, basePath)).toBe(true);
    expect(
      isValidReturnUrl('/portainer/addons/portainer-run', origin, basePath)
    ).toBe(true);
    expect(isValidReturnUrl('/#!/home', origin, basePath)).toBe(false);
    expect(isValidReturnUrl('/addons/portainer-run', origin, basePath)).toBe(
      false
    );
    expect(isValidReturnUrl('/portainer/api/users', origin, basePath)).toBe(
      false
    );
  });

  it('accepts the app document when its path has no trailing slash', () => {
    expect(isValidReturnUrl('/portainer#!/home', origin, '/portainer/')).toBe(
      true
    );
  });

  it('resolves against the absolute base href of the Docker Desktop extension', () => {
    const extensionOrigin = 'http://localhost:49000';

    expect(
      isValidReturnUrl('#!/home', extensionOrigin, `${extensionOrigin}/`)
    ).toBe(true);
    expect(
      isValidReturnUrl('/api/users', extensionOrigin, `${extensionOrigin}/`)
    ).toBe(false);
  });

  it('reads the base path from the base href of a sub-path install', () => {
    const base = document.createElement('base');
    base.id = 'base';
    base.setAttribute('href', '/portainer/');
    document.head.append(base);

    try {
      expect(isValidReturnUrl('/portainer/addons/portainer-run', origin)).toBe(
        true
      );
      expect(isValidReturnUrl('/portainer/api/users', origin)).toBe(false);
    } finally {
      base.remove();
    }
  });
});

describe('isSameDocumentUrl', () => {
  const currentUrl = 'http://localhost:9000/#!/auth';

  it('is true when only the hash differs', () => {
    expect(isSameDocumentUrl('#!/home', currentUrl)).toBe(true);
    expect(isSameDocumentUrl('http://localhost:9000/#!/home', currentUrl)).toBe(
      true
    );
  });

  it('is true when the hash is unchanged', () => {
    expect(isSameDocumentUrl('#!/auth', currentUrl)).toBe(true);
  });

  it('is false when the pathname or search differs', () => {
    expect(isSameDocumentUrl('/addons/portainer-run', currentUrl)).toBe(false);
    expect(isSameDocumentUrl('/?foo=bar#!/home', currentUrl)).toBe(false);
  });

  it('is false for another origin', () => {
    expect(
      isSameDocumentUrl('https://evil.example.com/#!/auth', currentUrl)
    ).toBe(false);
  });
});
