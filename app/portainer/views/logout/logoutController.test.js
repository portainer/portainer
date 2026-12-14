import { vi } from 'vitest';

import { clearLoginMethod, LoginMethod, setLoginMethod } from '@/react/auth/loginMethod';

import LogoutController from './logoutController';

vi.mock('angular', () => ({
  default: { module: () => ({ controller: vi.fn() }) },
}));

const OAUTH_LOGOUT_URI = 'https://idp.example.com/logout';

function buildController({ userId, loginMethod, oauthLogoutUri = OAUTH_LOGOUT_URI, transitionParams = {} }) {
  if (loginMethod) {
    setLoginMethod(loginMethod);
  }

  let user = userId === undefined ? {} : { ID: userId };
  const $state = { go: vi.fn() };
  const $window = { location: { href: '' } };
  const Authentication = {
    getUserDetails: () => user,
    logout: vi.fn(async () => {
      user = {};
      clearLoginMethod();
    }),
  };

  const controller = new LogoutController(
    vi.fn(),
    $state,
    { params: () => transitionParams },
    $window,
    Authentication,
    { getState: () => ({ application: { logo: '' } }) },
    { error: vi.fn() },
    { storeLogoutReason: vi.fn() },
    { publicSettings: async () => ({ OAuthLogoutURI: oauthLogoutUri }) }
  );

  return { controller, $state, $window };
}

describe('LogoutController', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('should send a password session to the login page when an OAuth logout URL is set', async () => {
    const { controller, $state, $window } = buildController({ userId: 1, loginMethod: LoginMethod.Password });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('');
  });

  it('should send a password session to the login page when the session expired', async () => {
    const { controller, $state, $window } = buildController({
      userId: 1,
      loginMethod: LoginMethod.Password,
      transitionParams: { error: 'Session expired' },
    });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('');
  });

  it('should send a password session with no loaded user details to the login page', async () => {
    const { controller, $state, $window } = buildController({ loginMethod: LoginMethod.Password });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('');
  });

  it('should send an OAuth session of the initial admin to the OAuth logout URL', async () => {
    const { controller, $state, $window } = buildController({ userId: 1, loginMethod: LoginMethod.OAuth });

    await controller.logoutAsync();

    expect($window.location.href).toBe(OAUTH_LOGOUT_URI);
    expect($state.go).not.toHaveBeenCalled();
  });

  it('should send an OAuth user to the OAuth logout URL', async () => {
    const { controller, $state, $window } = buildController({ userId: 2, loginMethod: LoginMethod.OAuth });

    await controller.logoutAsync();

    expect($window.location.href).toBe(OAUTH_LOGOUT_URI);
    expect($state.go).not.toHaveBeenCalled();
  });

  it('should send any session to the login page when no OAuth logout URL is set', async () => {
    const { controller, $state, $window } = buildController({
      userId: 2,
      loginMethod: LoginMethod.OAuth,
      oauthLogoutUri: '',
    });

    await controller.logoutAsync();

    expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
    expect($window.location.href).toBe('');
  });

  describe('when no login method was stored', () => {
    it('should send the initial admin to the login page', async () => {
      const { controller, $state, $window } = buildController({ userId: 1 });

      await controller.logoutAsync();

      expect($state.go).toHaveBeenCalledWith('portainer.auth', { reload: true });
      expect($window.location.href).toBe('');
    });

    it('should send any other user to the OAuth logout URL', async () => {
      const { controller, $window } = buildController({ userId: 2 });

      await controller.logoutAsync();

      expect($window.location.href).toBe(OAUTH_LOGOUT_URI);
    });
  });
});
