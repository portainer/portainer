import { describe, expect, it } from 'vitest';

import {
  convertToArrayOfStrings,
  parseArrayOfStrings,
  parseDotEnvFile,
} from './utils';

describe('parseArrayOfStrings', () => {
  it('parses simple key/value pairs', () => {
    expect(parseArrayOfStrings(['FOO=bar', 'EMPTY=', 'MISSING'])).toEqual([
      { name: 'FOO', value: 'bar', needsDeletion: false },
      { name: 'EMPTY', value: '', needsDeletion: false },
      { name: 'MISSING' },
    ]);
  });

  it('keeps values containing line breaks', () => {
    expect(
      parseArrayOfStrings([
        'NL=a\nb',
        'CRLF=c\r\nd',
        'MULTI=line1\nline2\nline3',
      ])
    ).toEqual([
      { name: 'NL', value: 'a\nb', needsDeletion: false },
      { name: 'CRLF', value: 'c\r\nd', needsDeletion: false },
      {
        name: 'MULTI',
        value: 'line1\nline2\nline3',
        needsDeletion: false,
      },
    ]);
  });

  it('keeps additional equals signs in the value', () => {
    expect(parseArrayOfStrings(['URL=a=b=c'])).toEqual([
      { name: 'URL', value: 'a=b=c', needsDeletion: false },
    ]);
  });
});

describe('convertToArrayOfStrings', () => {
  it('serializes values containing line breaks without dropping them', () => {
    expect(
      convertToArrayOfStrings([
        { name: 'NL', value: 'a\nb' },
        { name: 'EMPTY', value: '' },
        { name: 'MISSING' },
      ])
    ).toEqual(['NL=a\nb', 'EMPTY=', 'MISSING']);
  });

  it('round-trips multiline environment variables', () => {
    const env = ['NL=a\nb', 'CRLF=c\r\nd'];
    const parsed = parseArrayOfStrings(env);

    expect(convertToArrayOfStrings(parsed)).toEqual(env);
  });
});

describe('parseDotEnvFile', () => {
  it('parses lines and skips comments and blank lines', () => {
    expect(parseDotEnvFile('FOO=bar\n# comment\n\nBAZ=qux')).toEqual([
      { name: 'FOO', value: 'bar', needsDeletion: false },
      { name: 'BAZ', value: 'qux', needsDeletion: false },
    ]);
  });
});
