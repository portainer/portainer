import { describe, it, expect, vi, beforeEach } from 'vitest';

const factories = {};

const angularModule = {
  factory: vi.fn((name, depsAndFn) => {
    factories[name] = depsAndFn[depsAndFn.length - 1];
    return angularModule;
  }),
};

const angularMock = { module: vi.fn(() => angularModule) };
vi.stubGlobal('angular', angularMock);
vi.mock('angular', () => ({ default: angularMock, ...angularMock }));

vi.mock('@/react/hooks/useUser', () => ({
  hasAuthorizations: vi.fn(() => false),
}));

vi.mock('../users/queries/useLoadCurrentUser', () => ({
  getCurrentUser: vi.fn(async () => ({
    Id: 2,
    Username: 'alice',
    Role: 2,
    ThemeSettings: { color: 'auto' },
  })),
}));

vi.mock('./session-storage', () => ({
  clear: vi.fn(),
}));

await import('./localStorage.js');
await import('./authentication.js');

function createServices() {
  const store = new Map();
  const localStorageService = {
    set: (key, value) => store.set(key, value),
    get: (key) => (store.has(key) ? store.get(key) : null),
    remove: (...keys) => keys.forEach((key) => store.delete(key)),
    clearAll: () => store.clear(),
  };

  const LocalStorage = factories.LocalStorage(localStorageService);
  const Auth = {
    login: vi.fn(() => ({ $promise: Promise.resolve() })),
    logout: vi.fn(() => ({ $promise: Promise.resolve() })),
  };
  const OAuth = {
    validate: vi.fn(() => ({ $promise: Promise.resolve() })),
  };

  const Authentication = factories.Authentication(
    (fn, ...args) => fn(...args),
    { go: vi.fn() },
    Auth,
    OAuth,
    LocalStorage,
    { clean: vi.fn() },
    { clean: vi.fn(), currentEndpoint: vi.fn(), endpointID: vi.fn() },
    { autoTheme: vi.fn(), setTheme: vi.fn() }
  );

  return { Authentication, LocalStorage, store };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('Authentication OAuth session tracking', () => {
  it('marks session as OAuth on OAuthLogin and clears it on logout', async () => {
    const { Authentication, LocalStorage } = createServices();

    await Authentication.OAuthLogin('oauth-code');

    expect(Authentication.getUserDetails().ID).toBe(2);
    expect(LocalStorage.getIsOAuthLogin()).toBe(true);

    await Authentication.logout();

    expect(Authentication.getUserDetails()).toEqual({});
    expect(LocalStorage.getIsOAuthLogin()).toBe(false);
  });

  it('marks session as non-OAuth on internal login even if previous state was OAuth', async () => {
    const { Authentication, LocalStorage } = createServices();

    await Authentication.OAuthLogin('oauth-code');
    expect(LocalStorage.getIsOAuthLogin()).toBe(true);

    await Authentication.login('alice', 'secret');
    expect(LocalStorage.getIsOAuthLogin()).toBe(false);
  });
});
