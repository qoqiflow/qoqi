import { describe, expect, it } from 'vitest';
import { amount } from './measures';

describe('amount', () => {
  it('reads as a person writes it', () => {
    expect(amount(4.2, 'USD')).toBe('$4.20');
    expect(amount(12345, '{token}')).toBe('12.3k tokens');
    expect(amount(1, '{token}')).toBe('1 token');
    expect(amount(3, '')).toBe('3');
    expect(amount(250, 'ms')).toBe('250 ms');
  });
});
