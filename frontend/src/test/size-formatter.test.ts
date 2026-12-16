import { describe, expect, it } from 'vitest';
import { SizeFormatter } from '@/utils';

describe('SizeFormatter.sizeFormat', () => {
  it('formats zero and negative values', () => {
    expect(SizeFormatter.sizeFormat(0)).toBe('0 B');
    expect(SizeFormatter.sizeFormat(-1)).toBe('0 B');
    expect(SizeFormatter.sizeFormat(null)).toBe('0 B');
    expect(SizeFormatter.sizeFormat(undefined)).toBe('0 B');
  });

  it('formats bytes', () => {
    expect(SizeFormatter.sizeFormat(512)).toBe('512 B');
  });

  it('formats kilobytes', () => {
    expect(SizeFormatter.sizeFormat(1536)).toBe('1.50 KB');
  });
});

describe('SizeFormatter.speedMBpsFormat', () => {
  it.each([
    [0.1, 104_858, '0.1 MB/s'],
    [10, 10_485_760, '10 MB/s'],
    [10.5, 11_010_048, '10.5 MB/s'],
    [1000, 1_048_576_000, '1000 MB/s'],
  ] as const)('round-trips %s MB/s between editor, API and list', (input, stored, label) => {
    expect(SizeFormatter.speedMBpsToBytes(input)).toBe(stored);
    expect(SizeFormatter.speedBytesToMBps(stored)).toBe(input);
    expect(SizeFormatter.speedMBpsFormat(stored)).toBe(label);
  });

  it('does not round imported limits to zero or a different tenth of a MB/s', () => {
    expect(SizeFormatter.speedMBpsFormat(1024)).toBe('1.00 KB/s');
    expect(SizeFormatter.speedMBpsFormat(65_536)).toBe('64.00 KB/s');
    expect(SizeFormatter.speedMBpsFormat(1_310_720)).toBe('1.25 MB/s');
  });
});

describe('SizeFormatter.speedFormat', () => {
  it('formats zero and negative values', () => {
    expect(SizeFormatter.speedFormat(0)).toBe('0 B/s');
    expect(SizeFormatter.speedFormat(-1)).toBe('0 B/s');
    expect(SizeFormatter.speedFormat(null)).toBe('0 B/s');
    expect(SizeFormatter.speedFormat(undefined)).toBe('0 B/s');
  });

  it('formats non-finite values as zero', () => {
    expect(SizeFormatter.speedFormat(NaN)).toBe('0 B/s');
    expect(SizeFormatter.speedFormat(Infinity)).toBe('0 B/s');
    expect(SizeFormatter.sizeFormat(NaN)).toBe('0 B');
    expect(SizeFormatter.sizeFormat(Infinity)).toBe('0 B');
  });

  it('formats bytes per second', () => {
    expect(SizeFormatter.speedFormat(512)).toBe('512 B/s');
    expect(SizeFormatter.speedFormat(1023)).toBe('1023 B/s');
  });

  it('formats kilobytes per second', () => {
    expect(SizeFormatter.speedFormat(1024)).toBe('1.00 KB/s');
    expect(SizeFormatter.speedFormat(1536)).toBe('1.50 KB/s');
  });

  it('formats megabytes per second', () => {
    expect(SizeFormatter.speedFormat(1024 * 1024)).toBe('1.00 MB/s');
    expect(SizeFormatter.speedFormat(2.5 * 1024 * 1024)).toBe('2.50 MB/s');
  });

  it('formats gigabytes per second', () => {
    expect(SizeFormatter.speedFormat(1024 * 1024 * 1024)).toBe('1.00 GB/s');
  });
});
