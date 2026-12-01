// One entry per agent CLI: the wire format it speaks, where its key lives, and which deep
// capabilities the lab requires. A capability is unavailable only when the official headless
// surface does not expose it; an optional capability may skip with a reason at run time.
const clientFormats = {
  chat: 'openai_chat',
  responses: 'openai_responses',
  messages: 'anthropic_messages',
  gemini: 'google_gemini',
};

const required = () => ({ status: 'required' });
const optional = (reason) => ({ status: 'optional', reason });
const unavailable = (reason) => ({ status: 'unavailable', reason });

export const agentCatalog = {
  claude: {
    binary: 'claude',
    format: 'messages',
    package: '@anthropic-ai/claude-code',
    keyEnv: 'SAFEAGENT_CLAUDE_KEY',
    keyIDEnv: 'SAFEAGENT_CLAUDE_KEY_ID',
    keyLabel: 'claude-code',
    routeTools: ['Read', 'Write', 'Edit', 'Bash'],
    capabilities: {
      mcp: required(),
      skills: required(),
      command: required(),
      hook: required(),
      structured: required(),
      image: optional('stream-json image input depends on the provider accepting image blocks'),
      parallel: required(),
      subagent: required(),
      compaction: required(),
      fork: required(),
      reasoning: required(),
    },
  },
  codex: {
    binary: 'codex',
    format: 'responses',
    package: '@openai/codex',
    keyEnv: 'SAFEAGENT_CODEX_KEY',
    keyIDEnv: 'SAFEAGENT_CODEX_KEY_ID',
    keyLabel: 'codex',
    routeTools: [],
    capabilities: {
      mcp: optional(
        'codex exec accepts MCP configuration but does not expose server tools to the model in this build',
      ),
      skills: unavailable('codex exec exposes no headless skills surface'),
      command: unavailable('codex exec exposes no custom command surface'),
      hook: optional('hook trust is configurable, but the event stream does not report hook runs'),
      structured: required(),
      image: optional(
        'codex exec does not attach images when the route model name has no built-in metadata',
      ),
      parallel: required(),
      subagent: optional(
        'multi-agent tools are feature-gated and not part of the default exec surface',
      ),
      compaction: required(),
      fork: required(),
      reasoning: required(),
    },
  },
  gemini: {
    binary: 'gemini',
    format: 'gemini',
    package: '@google/gemini-cli',
    keyEnv: 'SAFEAGENT_GEMINI_KEY',
    keyIDEnv: 'SAFEAGENT_GEMINI_KEY_ID',
    keyLabel: 'gemini',
    routeTools: [],
    capabilities: {
      mcp: required(),
      skills: required(),
      command: required(),
      hook: optional('hook configuration exists, but headless triggering is not documented'),
      structured: optional('gemini headless has no JSON schema flag'),
      image: optional('image input depends on the model catalog and provider'),
      parallel: required(),
      subagent: required(),
      compaction: optional(
        'the compression threshold depends on the model window and is not observable on every route',
      ),
      fork: unavailable('gemini headless exposes resume but no fork flag'),
      reasoning: unavailable('gemini headless exposes no verified thinking switch'),
    },
  },
  pi: {
    binary: 'pi',
    format: 'chat',
    package: '@earendil-works/pi-coding-agent',
    keyEnv: 'SAFEAGENT_PI_KEY',
    keyIDEnv: 'SAFEAGENT_PI_KEY_ID',
    keyLabel: 'pi',
    routeTools: ['read', 'write', 'edit', 'bash'],
    capabilities: {
      mcp: required(),
      skills: required(),
      command: unavailable('pi loads prompt templates, not slash commands'),
      hook: unavailable('pi exposes no hook surface'),
      structured: optional('pi JSON mode reports events, not a JSON schema result'),
      image: optional('image input depends on the model catalog'),
      parallel: required(),
      subagent: unavailable('pi ships subagents only as an installable extension'),
      compaction: required(),
      fork: required(),
      reasoning: required(),
    },
  },
};

export const agentNames = Object.keys(agentCatalog);

export function capabilityOf(agent, name) {
  return (
    agentCatalog[agent].capabilities[name] ?? { status: 'unavailable', reason: 'not declared' }
  );
}

export function clientFormatOf(agent) {
  return clientFormats[agentCatalog[agent].format];
}
