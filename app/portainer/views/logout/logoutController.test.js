import { describe, it, expect, vi, beforeEach } from 'vitest';

import { dispatchCacheRefreshEvent } from '@/portainer/services/http-request.helper';
import { cleanReturnUrl } from '@/react/portainer/helpers/returnUrl';

import LogoutController from './logoutController.js';

vi.mock('angular', () => {
  const module = { controller: vi.fn() };
  return { default: { module: vi.fn(() => module) }, module: vi.fn(() => module) };
});

vi.mock('@/portainer/services/http-request.helper', () => ({
  dispatchCacheRefreshEvent: vi.fn(),
}));

vi.mock('@/react/portainer/helpers/returnUrl', () => ({
  cleanReturnUrl: vi.fn(),
}));

function buildController({ userId, isOAuthLogin = false, oauthLogoutUri = 'https://login.microsoftonline.com/tenant/oauth2/v2.0/logout', logoutRejects = false, errorParam } = {}) {
  let currentUser = userId !== undefined ? { ID: userId } : {};
  let storedOAuthLogin = isOAuthLogin;

  const $state = { go: vi.fn() };
  const $window = { location: { href: 'http://localhost:9000/#!/logout' } };
  const $transition$ = { params: () => ({ error: errorParam }) };

  const LocalStorage = {
    storeLogoutReason: vi.fn(),
    getIsOAuthLogin: vi.fn(() => storedOAuthLogin),
  };

  const Authentication = {
    getUserDetails: vi.fn(() => currentUser),
    logout: vi.fn(async () => {
      // Simulate real Authentication.logout() clearing user data and auth storage
      currentUser = {};
      storedOAuthLogin = false;
      if (logoutRejects) {
        throw new Error('logout failed');
      }
    }),
  };

  const StateManager = {
    getState: () => ({ application: { logo: '' } }),
  };

  const Notifications = { error: vi.fn() };
  const SettingsService = {
    publicSettings: vi.fn(async () => ({ OAuthLogoutURI: oauthLogoutUri })),
  };

  const controller = new LogoutController((fn) => fn(), $state, $transition$, $window, Authentication, StateManager, Notifications, LocalStorage, SettingsService);

  return { controller, $state, $window, Authentication, LocalStorage, Notifications };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('LogoutController', () => {
  it('redirects internal initial admin (ID 1) to portainer.auth instead of OAuthLogoutURI', async () => {
    const { controller, $state, $window } = buildController({
      userId: 1,
      isOAuthLogin: false,
    });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('http://localhost:9000/#!/logout');
    expect(dispatchCacheRefreshEvent).toHaveBeenCalled();
    expect(cleanReturnUrl).toHaveBeenCalled();
  });

  it('redirects internal non-admin user (ID > 1) to portainer.auth instead of OAuthLogoutURI', async () => {
    const { controller, $state, $window } = buildController({
      userId: 2,
      isOAuthLogin: false,
    });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('http://localhost:9000/#!/logout');
  });

  it('redirects OAuth user (ID !== 1) to OAuthLogoutURI when configured', async () => {
    const oauthLogoutUri = 'https://login.microsoftonline.com/tenant/oauth2/v2.0/logout';
    const { controller, $state, $window } = buildController({
      userId: 2,
      isOAuthLogin: true,
      oauthLogoutUri,
    });

    await controller.logoutAsync();

    expect($window.location.href).toBe(oauthLogoutUri);
    expect($state.go).not.toHaveBeenCalled();
  });

  it('redirects user ID 1 to portainer.auth even if isOAuthLogin were true', async () => {
    const { controller, $state, $window } = buildController({
      userId: 1,
      isOAuthLogin: true,
    });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('http://localhost:9000/#!/logout');
  });

  it('redirects unauthenticated session (no user ID) to portainer.auth', async () => {
    const { controller, $state, $window } = buildController({
      userId: undefined,
      isOAuthLogin: true,
    });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('http://localhost:9000/#!/logout');
  });

  it('redirects OAuth user to portainer.auth when OAuthLogoutURI is not configured', async () => {
    const { controller, $state, $window } = buildController({
      userId: 2,
      isOAuthLogin: true,
      oauthLogoutUri: '',
    });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('http://localhost:9000/#!/logout');
  });

  it('still redirects to portainer.auth for internal user when Authentication.logout() rejects', async () => {
    const { controller, $state, $window, LocalStorage } = buildController({
      userId: 1,
      isOAuthLogin: false,
      logoutRejects: true,
      errorParam: 'Session expired',
    });

    await expect(controller.logoutAsync()).rejects.toThrow('logout failed');

    expect(LocalStorage.storeLogoutReason).toHaveBeenCalledWith('Session expired');
    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('http://localhost:9000/#!/logout');
  });
});
