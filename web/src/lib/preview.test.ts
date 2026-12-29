import { describe, expect, it } from 'vitest';
import { previewHref } from './preview';

const both = ['http://localhost:7702', 'https://mac.local:7744'];

describe('previewHref', () => {
  it('opens the preview where the app was opened', () => {
    expect(previewHref('http://localhost:7702', both, 'localhost')).toBe('http://localhost:7702/');
    expect(previewHref('http://localhost:7702', both, 'mac.local')).toBe('https://mac.local:7744/');
    expect(previewHref('http://localhost:7702/a/b?c=1#d', both, 'mac.local')).toBe('https://mac.local:7744/a/b?c=1#d');
  });
  it('leaves every other link alone', () => {
    expect(previewHref('https://example.com/x', both, 'mac.local')).toBe('https://example.com/x');
    expect(previewHref('http://localhost:7702', both, 'elsewhere')).toBe('http://localhost:7702');
    expect(previewHref('not a url', both, 'mac.local')).toBe('not a url');
  });
  it('changes nothing on a server with one preview address', () => {
    expect(previewHref('https://box.ts.net:8443', ['https://box.ts.net:8443'], 'box.ts.net')).toBe('https://box.ts.net:8443');
    expect(previewHref('https://box.ts.net:8443', null, 'box.ts.net')).toBe('https://box.ts.net:8443');
  });
});
