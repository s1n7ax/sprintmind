// Model chip labels. A Pi model value names its platform: "chatgpt/<id>"
// runs on the ChatGPT plan, "cursor/<id>" on Cursor, and every other Pi model
// is an OpenRouter id.

import type { AgentKind, Platform } from './types';

/** Cursor's Auto by model value: its default mode, and each Auto mode. */
const AUTO_LABEL: Record<string, string> = {
  'cursor/auto-smart': 'Auto',
  'cursor/auto-smart@balanced': 'Auto Balance',
  'cursor/auto-smart@intelligence': 'Auto Intelligence',
  'cursor/auto-smart@cost': 'Auto Cost',
};

/** Short chip label for a model id: "opus" → "Opus", "deepseek/deepseek-v4.1-flash" → "deepseek-v4.1-flash", "cursor/auto-smart@cost" → "Auto Cost". */
export function modelLabel(id: string): string {
  if (Object.hasOwn(AUTO_LABEL, id)) return AUTO_LABEL[id];
  const base = id.includes('/') ? id.slice(id.lastIndexOf('/') + 1) : id;
  return id.includes('/') ? base : base.charAt(0).toUpperCase() + base.slice(1);
}

/** A platform Pi runs on. */
export type PiPlatform = Exclude<Platform, 'claude'>;

/** The platforms Pi runs on, as the app names them. */
export const PI_PLATFORM_LABEL: Record<PiPlatform, string> = { chatgpt: 'ChatGPT plan', cursor: 'Cursor', openrouter: 'OpenRouter' };

/** Every AI service the app can use, as it names them, in the order it offers them. */
export const PLATFORM_LABEL: Record<Platform, string> = { claude: 'Claude', ...PI_PLATFORM_LABEL };

/** The platform a Pi model value runs on. */
export function piPlatform(model: string): PiPlatform {
  if (model.startsWith('chatgpt/')) return 'chatgpt';
  if (model.startsWith('cursor/')) return 'cursor';
  return 'openrouter';
}

/** The platform a run of an agent with a model uses. */
export const platformOf = (agent: AgentKind, model: string): Platform => (agent === 'pi' ? piPlatform(model) : 'claude');

/**
 * Chip label for an agent's model: a Pi model names its platform, since the
 * same model can run on several ("gpt-5.5 · ChatGPT plan", "gpt-5.5 · OpenRouter").
 */
export function agentModelLabel(kind: AgentKind, model: string): string {
  if (kind !== 'pi' || !model) return modelLabel(model);
  return `${modelLabel(model)} · ${PI_PLATFORM_LABEL[piPlatform(model)]}`;
}
