import { describe, it, expect, vi } from 'vitest';

import LogoutController from './logoutController.js';

const OAUTH_LOGOUT_URI = 'https://login.example.com/logout';

vi.mock('angular', () => {
  const module = { controller: vi.fn() };
  return { default: { module: vi.fn(() => module) }, module: vi.fn(() => module) };
});

vi.mock('@/react/portainer/helpers/returnUrl', () => ({
  cleanReturnUrl: vi.fn(),
}));

vi.mock('@/portainer/services/http-request.helper', () => ({
  dispatchCacheRefreshEvent: vi.fn(),
}));

function buildController(userId) {
  let user = { ID: userId };
  const $state = { go: vi.fn() };
  const $window = { location: { href: '' } };
  const Authentication = {
    logout: vi.fn(async () => {
      user = {};
    }),
    getUserDetails: () => user,
  };

  const controller = new LogoutController(
    vi.fn(),
    $state,
    { params: () => ({}) },
    $window,
    Authentication,
    { getState: () => ({ application: {} }) },
    { error: vi.fn() },
    { storeLogoutReason: vi.fn() },
    { publicSettings: () => Promise.resolve({ OAuthLogoutURI: OAUTH_LOGOUT_URI }) }
  );

  return { controller, $state, $window };
}

describe('LogoutController', () => {
  it('returns the initial admin to the login page instead of the OAuth logout URL', async () => {
    const { controller, $state, $window } = buildController(1);

    await controller.logoutAsync();

    expect($window.location.href).toBe('');
    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
  });

  it('redirects other users to the OAuth logout URL', async () => {
    const { controller, $state, $window } = buildController(2);

    await controller.logoutAsync();

    expect($window.location.href).toBe(OAUTH_LOGOUT_URI);
    expect($state.go).not.toHaveBeenCalled();
  });
});
