import { assertReplacementDidNotFail } from './useCreateMutation';

describe('assertReplacementDidNotFail', () => {
  it('allows a running replacement', () => {
    expect(() =>
      assertReplacementDidNotFail(
        { Status: 'running', Running: true, ExitCode: 0 },
        '/rb'
      )
    ).not.toThrow();
  });

  it('allows a replacement that exited with code 0', () => {
    expect(() =>
      assertReplacementDidNotFail(
        { Status: 'exited', Running: false, ExitCode: 0 },
        '/rb'
      )
    ).not.toThrow();
  });

  it('throws for a replacement that exited with a non-zero code', () => {
    expect(() =>
      assertReplacementDidNotFail(
        { Status: 'exited', Running: false, ExitCode: 1 },
        '/rb'
      )
    ).toThrow(/exited with code 1.*kept as \/rb-old/);
  });

  it('throws for a restarting replacement with a non-zero code', () => {
    expect(() =>
      assertReplacementDidNotFail(
        { Status: 'restarting', Running: false, ExitCode: 137 },
        '/rb'
      )
    ).toThrow(/exited with code 137/);
  });

  it('throws for a dead replacement', () => {
    expect(() =>
      assertReplacementDidNotFail(
        { Status: 'dead', Running: false, ExitCode: 1 },
        '/rb'
      )
    ).toThrow();
  });

  it('allows a missing state', () => {
    expect(() => assertReplacementDidNotFail(undefined, '/rb')).not.toThrow();
  });
});
