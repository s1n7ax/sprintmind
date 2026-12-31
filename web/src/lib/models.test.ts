import { describe, expect, it } from 'vitest';
import { agentModelLabel, modelLabel, piPlatform, PLATFORM_LABEL, platformOf } from './models';

describe('model chip labels', () => {
  it('keeps Claude models as they were', () => {
    expect(agentModelLabel('claude', 'opus')).toBe('Opus');
    expect(modelLabel('deepseek/deepseek-v4.1-flash')).toBe('deepseek-v4.1-flash');
  });
  it('names the platform of every Pi model, so a model on both is two chips', () => {
    expect(agentModelLabel('pi', 'chatgpt/gpt-5.5')).toBe('gpt-5.5 · ChatGPT plan');
    expect(agentModelLabel('pi', 'openai/gpt-5.5')).toBe('gpt-5.5 · OpenRouter');
    expect(agentModelLabel('pi', 'cursor/composer-2.5')).toBe('composer-2.5 · Cursor');
    expect(agentModelLabel('pi', 'chatgpt/gpt-5.5')).not.toBe(agentModelLabel('pi', 'openai/gpt-5.5'));
  });
  it('reads a Pi model from before the ChatGPT plan as OpenRouter', () => {
    expect(piPlatform('anthropic/claude-sonnet-latest')).toBe('openrouter');
    expect(piPlatform('chatgpt/gpt-6.2-sol')).toBe('chatgpt');
  });
  it("names Cursor's Auto modes, and plain Auto from before them", () => {
    expect(modelLabel('cursor/auto-smart@balanced')).toBe('Auto Balance');
    expect(modelLabel('cursor/auto-smart@intelligence')).toBe('Auto Intelligence');
    expect(agentModelLabel('pi', 'cursor/auto-smart@cost')).toBe('Auto Cost · Cursor');
    expect(agentModelLabel('pi', 'cursor/auto-smart')).toBe('Auto · Cursor');
  });
  it('leaves an empty model empty', () => {
    expect(agentModelLabel('pi', '')).toBe('');
  });
});

describe('platformOf', () => {
  it('names the AI service of every agent and model', () => {
    expect(platformOf('claude', 'opus')).toBe('claude');
    expect(platformOf('pi', 'chatgpt/gpt-5.5')).toBe('chatgpt');
    expect(platformOf('pi', 'cursor/composer-2.5')).toBe('cursor');
    expect(platformOf('pi', 'openai/gpt-5.5')).toBe('openrouter');
    expect(Object.keys(PLATFORM_LABEL)).toEqual(['claude', 'chatgpt', 'cursor', 'openrouter']);
  });
});
