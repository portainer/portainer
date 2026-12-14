import { keyBuilder } from '@/react/hooks/useLocalStorage';

import {
  clearLoginMethod,
  getLoginMethod,
  LoginMethod,
  setLoginMethod,
} from './loginMethod';

describe('loginMethod', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('should return the stored login method', () => {
    setLoginMethod(LoginMethod.OAuth);

    expect(getLoginMethod()).toBe(LoginMethod.OAuth);
  });

  it('should return undefined when no login method is stored', () => {
    expect(getLoginMethod()).toBeUndefined();
  });

  it('should return undefined when the stored value is not a login method', () => {
    localStorage.setItem(keyBuilder('LOGIN_METHOD'), JSON.stringify('ldap'));

    expect(getLoginMethod()).toBeUndefined();
  });

  it('should forget the login method once cleared', () => {
    setLoginMethod(LoginMethod.Password);

    clearLoginMethod();

    expect(getLoginMethod()).toBeUndefined();
  });
});
