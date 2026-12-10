import { concatLogsToString } from './concatLogsToString';
import { NEW_LINE_BREAKER } from './constants';
import { formatJSONLine } from './formatJSONLogs';
import { formatLogs } from './formatLogs';
import { formatZerologLogs } from './formatZerologLogs';

describe('formatJSONLine', () => {
  it('builds the plain-text line once for each field', () => {
    const raw = JSON.stringify({
      time: '2026-01-01 00:00:00.000',
      request_id: 'abc',
      level: 'INFO',
      path: '/app/main.py:handler:10',
      message: 'hello',
    });

    const [{ line }] = formatJSONLine(raw);

    expect(line).toBe(
      '2026-01-01 00:00:00.000 INFO hello | request_id=abc path=/app/main.py:handler:10'
    );
  });

  it('keeps the docker timestamp prefix once', () => {
    const timestamp = '2026-01-01T00:00:00.000000000Z';
    const raw = `${timestamp} ${JSON.stringify({ level: 'info', message: 'hello' })}`;

    const [{ line }] = formatJSONLine(raw, true);

    expect(line.split(timestamp)).toHaveLength(2);
    expect(line.startsWith(timestamp)).toBe(true);
    expect(line.split('INF')).toHaveLength(2);
    expect(line.endsWith('INF hello ')).toBe(true);
  });
});

describe('formatZerologLogs', () => {
  it('builds the plain-text line once for each field', () => {
    const [{ line }] = formatZerologLogs(
      '2022/02/01 04:30AM INF path/to/file.go:12 > hello | key=value other=1'
    );

    expect(line).toBe(
      '2022/02/01 04:30AM INF to/file.go:12 > hello | key=value other=1'
    );
  });
});

describe('downloaded logs', () => {
  it('contains each JSON log line once', () => {
    const raw = JSON.stringify({
      time: '2026-01-01 00:00:00.000',
      level: 'INFO',
      message: 'hello',
      request_id: 'abc',
    });

    const text = concatLogsToString(formatLogs(raw));

    expect(text).toBe(
      `2026-01-01 00:00:00.000 INFO hello | request_id=abc${NEW_LINE_BREAKER}`
    );
  });
});
