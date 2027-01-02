import { describe, expect, it } from 'vitest';
import { LONG_WORD as W, lengthen, shorten } from './longText';

describe('lengthen', () => {
  it('reaches every text, also in fields it has never heard of', () => {
    expect(lengthen({ title: 'Fix the bug', brandNew: [{ note: 'daily' }] })).toEqual({
      title: `Fix ${W} the bug`,
      brandNew: [{ note: `daily ${W}` }],
    });
  });

  it('keeps machine values', () => {
    const v = {
      id: 'r1',
      status: 'done',
      createdAt: '2027-01-01T10:00:00Z',
      url: 'https://example.com/a',
      showIf: { question: 'snap', anyOf: ['a b'] },
      models: { claude: ['opus'] },
      n: 3,
      empty: '',
      gone: null,
    };
    expect(lengthen(v)).toEqual(v);
  });

  it('tells file names from artifact ids', () => {
    expect(lengthen({ files: ['SKILL.md', 'shot-desk'] })).toEqual({ files: [`SKILL.md ${W}`, 'shot-desk'] });
  });

  it('keeps the shape of markdown', () => {
    const md = '## 1. The card shows — ✅ PASS\n\n**Why:** The reply failed.\n\n| Before | After |\n|---|---|\n| old text | new |\n\n```sh\ngo test ./...\n```';
    expect(lengthen(md)).toBe(
      `## 1. The ${W} card shows — ✅ PASS\n\n**Why:** The ${W} reply failed.\n\n| Before | After |\n|---|---|\n| old ${W} text | new |\n\n\`\`\`sh\ngo ${W} test ./...\n\`\`\``,
    );
  });
});

it('shorten undoes lengthen in text, JSON and paths', () => {
  const text = 'Fix the bug\n- daily';
  expect(shorten(lengthen(text))).toBe(text);
  expect(JSON.parse(shorten(JSON.stringify(lengthen({ text }))))).toEqual({ text });
  expect(shorten(`/api/skills/${encodeURIComponent(lengthen('verify'))}/files`)).toBe('/api/skills/verify/files');
});
