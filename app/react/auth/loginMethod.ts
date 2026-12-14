import { get, keyBuilder, set } from '@/react/hooks/useLocalStorage';

export const LoginMethod = {
  Password: 'password',
  OAuth: 'oauth',
} as const;

export type LoginMethod = (typeof LoginMethod)[keyof typeof LoginMethod];

const LOGIN_METHOD_KEY = 'LOGIN_METHOD';

export function setLoginMethod(method: LoginMethod) {
  set(LOGIN_METHOD_KEY, method);
}

export function getLoginMethod(): LoginMethod | undefined {
  const method = get<unknown>(LOGIN_METHOD_KEY, undefined);
  return isLoginMethod(method) ? method : undefined;
}

export function clearLoginMethod() {
  localStorage.removeItem(keyBuilder(LOGIN_METHOD_KEY));
}

function isLoginMethod(value: unknown): value is LoginMethod {
  return value === LoginMethod.Password || value === LoginMethod.OAuth;
}
