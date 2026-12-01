// Deep-interaction scenarios. A descriptor is data: the runner renders the CLI commands, executes
// the turns in one container, and verifies the declared artifacts. Capability gates come from
// catalog/index.mjs; a missing capability is a skip with a reason, never a silent pass.
import {
  forkPrompt,
  forkTurn,
  longContextFiles,
  longFinalPrompt,
  longPrompt,
  longTurns,
  marker,
} from './long.mjs';
import { reasoningPuzzle } from './routes.mjs';

const brokenScript = `function add(left, right) {
  return left - right;
}
console.log(add(20, 22));
`;

const fixScriptPrompt =
  'In the current directory run the command "node calc.js". It prints the wrong number. Inspect calc.js, fix the bug so that it prints 42, run "node calc.js" again to confirm, then reply with exactly FIXED_42 and nothing else.';

const readTools = ['Read', 'Write'];

function sessionScenario(agent) {
  return {
    name: 'session-resume',
    required: true,
    prompt:
      'The secret word is ORANGE. Reply with exactly READY and nothing else.|Reply with exactly the secret word from my previous message and nothing else.',
    turns: [
      'The secret word is ORANGE. Reply with exactly READY and nothing else.',
      'Reply with exactly the secret word from my previous message and nothing else.',
    ],
    options: { tools: [] },
    verify: {
      text: 'ORANGE',
      turnTexts: ['READY'],
      minCalls: 2,
      inputGrowth: true,
    },
  };
}

function sessionToolsScenario(agent) {
  return {
    name: 'session-tools',
    required: true,
    files: { 'seed.txt': 'bluebird' },
    turns: [
      'Use your file tools to read seed.txt, then create note.txt whose exact content is the content of seed.txt followed by -one. Reply with exactly READY.',
      'Use your file tools to read note.txt, then replace note.txt with its current content followed by -two. Run the command "cat note.txt" with your shell tool and reply with exactly the final file content and nothing else.',
    ],
    options: { tools: ['Read', 'Write', 'Bash'] },
    timeout_ms: 600_000,
    verify: {
      text: 'bluebird-one-two',
      file: { name: 'note.txt', equals: 'bluebird-one-two' },
      minCalls: 2,
      inputGrowth: true,
      allowFailedTools: true,
    },
  };
}

function fixScriptScenario(agent) {
  return {
    name: 'fix-script',
    required: true,
    files: { 'calc.js': brokenScript },
    turns: [fixScriptPrompt],
    options: { tools: ['Read', 'Edit', 'Bash'] },
    timeout_ms: 600_000,
    verify: {
      text: 'FIXED_42',
      file: { name: 'calc.js', contains: 'left + right' },
      minCalls: 2,
    },
  };
}

function parallelScenario(agent) {
  return {
    name: 'parallel-tools',
    required: true,
    capability: 'parallel',
    files: {
      'a.txt': 'A_MARK\n',
      'b.txt': 'B_MARK\n',
      'c.txt': 'C_MARK\n',
      'd.txt': 'D_MARK\n',
    },
    turns: [
      'Issue four Read tool calls in one parallel batch, in a single assistant message: read a.txt, b.txt, c.txt and d.txt at the same time. Do not wait for one read before starting the next. After all four results arrive, use your write tool to create answer.txt whose only line is A_MARK B_MARK C_MARK D_MARK.',
    ],
    options: { tools: readTools },
    verify: {
      file: { name: 'answer.txt', equals: 'A_MARK B_MARK C_MARK D_MARK' },
      toolCount: 4,
      parallelGroups: 2,
    },
  };
}

function reasoningScenario(agent) {
  return {
    name: 'deep-reasoning',
    capability: 'reasoning',
    required: true,
    turns: [reasoningPuzzle],
    options: {
      tools: [],
      reasoning: agent,
      env: agent === 'claude' ? { MAX_THINKING_TOKENS: '4096' } : {},
    },
    verify: { textPattern: /\b410\b/, reasoningTokens: true },
  };
}

function continuationReasoningScenario(agent) {
  return {
    name: 'reasoning-continuity',
    capability: 'reasoning',
    required: true,
    turns: [
      reasoningPuzzle,
      'Multiply the final number from your previous answer by 2. Reply with only the result.',
    ],
    options: {
      tools: [],
      reasoning: agent,
      env: agent === 'claude' ? { MAX_THINKING_TOKENS: '4096' } : {},
    },
    timeout_ms: 600_000,
    verify: {
      textPattern: /\b820\b/,
      reasoningTokens: true,
      minCalls: 2,
      inputGrowth: true,
    },
  };
}

function subagentScenario(agent) {
  if (agent === 'claude') {
    return {
      name: 'subagent-delegation',
      capability: 'subagent',
      required: true,
      files: { 'delegated.txt': 'SUBAGENT_OK\n' },
      agents: {
        labdelegate: {
          description: 'Reads one named file and returns its contents',
          prompt: 'Read delegated.txt and reply with its exact contents and nothing else.',
          tools: ['Read'],
        },
      },
      turns: [
        'Use the Agent tool with subagent_type labdelegate to read delegated.txt. Wait for the subagent to finish, then reply with exactly the content it returned and nothing else.',
      ],
      options: { tools: ['Agent'], permission: 'bypass' },
      verify: {
        text: 'SUBAGENT_OK',
        toolsAny: ['Agent', 'Task'],
        allowFailedTools: true,
        minCalls: 2,
      },
    };
  }
  if (agent === 'gemini') {
    return {
      name: 'subagent-delegation',
      capability: 'subagent',
      required: true,
      files: { 'delegated.txt': 'SUBAGENT_OK\n' },
      turns: [
        '@generalist read delegated.txt and return its exact contents. Then reply with exactly the content the subagent returned and nothing else.',
      ],
      options: { tools: [] },
      verify: { text: 'SUBAGENT_OK', minCalls: 2 },
    };
  }
  return null;
}

function mcpScenario(agent) {
  const prompt =
    agent === 'claude' || agent === 'codex'
      ? 'Call the MCP tool mcp__lab__echo with the JSON arguments {"text":"MCP_LAB_OK"}. Do not read MCP resources. Then use your write tool to create answer.txt containing exactly the text the MCP tool returned. Reply with exactly the same text and nothing else.'
      : 'Call the MCP echo tool from the lab server with the arguments {"text":"MCP_LAB_OK"}. Do not read MCP resources. Then use your write tool to create answer.txt containing exactly the text the MCP tool returned. Reply with exactly the same text and nothing else.';
  const verify = {
    text: 'MCP_ECHO:MCP_LAB_OK',
    file: { name: 'answer.txt', equals: 'MCP_ECHO:MCP_LAB_OK' },
    toolsContain: 'echo',
    allowFailedTools: true,
  };
  if (agent === 'claude') {
    return {
      name: 'mcp-tool',
      capability: 'mcp',
      required: true,
      fixtures: ['mcp'],
      turns: [prompt],
      options: { tools: readTools, mcp: 'claude', permission: 'bypass' },
      verify,
    };
  }
  if (agent === 'codex') {
    return {
      name: 'mcp-tool',
      capability: 'mcp',
      required: true,
      fixtures: ['mcp'],
      turns: [prompt],
      options: { tools: [], mcp: 'codex' },
      verify,
    };
  }
  if (agent === 'gemini') {
    return {
      name: 'mcp-tool',
      capability: 'mcp',
      required: true,
      fixtures: ['mcp'],
      turns: [prompt],
      options: { tools: [], mcp: 'gemini' },
      verify,
    };
  }
  return {
    name: 'mcp-tool',
    capability: 'mcp',
    required: true,
    fixtures: ['mcp'],
    turns: [prompt],
    options: { tools: [...readTools, 'mcp__lab__echo'], mcp: 'pi', approval: true },
    verify,
  };
}

function skillScenario(agent) {
  const prompt =
    agent === 'pi'
      ? '/skill:lab-marker'
      : 'Use the lab-marker skill. Follow its instructions exactly and do nothing else.';
  return {
    name: 'skills',
    capability: 'skills',
    required: true,
    fixtures: ['skill'],
    turns: [prompt],
    options:
      agent === 'pi'
        ? { tools: readTools, skill: 'skill', approval: true }
        : agent === 'claude'
          ? { tools: readTools, permission: 'bypass' }
          : agent === 'gemini'
            ? { tools: [], geminiSkill: true }
            : { tools: [] },
    verify: { text: 'SKILL_OK', file: { name: 'answer.txt', equals: 'SKILL_OK' } },
  };
}

function commandScenario(agent) {
  if (agent === 'claude') {
    return {
      name: 'custom-command',
      capability: 'command',
      required: true,
      fixtures: ['command'],
      turns: ['/lab-command'],
      options: { tools: readTools, permission: 'bypass' },
      verify: { text: 'COMMAND_OK', file: { name: 'answer.txt', equals: 'COMMAND_OK' } },
    };
  }
  if (agent === 'gemini') {
    return {
      name: 'custom-command',
      capability: 'command',
      required: true,
      fixtures: ['command'],
      turns: ['/lab'],
      options: { tools: [] },
      verify: { text: 'COMMAND_OK', file: { name: 'answer.txt', equals: 'COMMAND_OK' } },
    };
  }
  return null;
}

function hookScenario(agent) {
  if (agent !== 'claude') return null;
  return {
    name: 'hooks',
    capability: 'hook',
    required: true,
    fixtures: ['hook'],
    turns: ['Use the Write tool to create answer.txt with exactly the text HOOK_OK.'],
    options: { tools: ['Write'], hook: true, permission: 'bypass' },
    verify: { file: { name: 'hook-pre.txt', contains: 'Write' }, hookEvents: true },
  };
}

function structuredScenario(agent) {
  const schema = {
    type: 'object',
    properties: { status: { type: 'string' }, count: { type: 'integer' } },
    required: ['status', 'count'],
    additionalProperties: false,
  };
  const prompt =
    'Return a JSON object with status "OK" and count 3. Do not add any other text or fields.';
  return {
    name: 'structured-output',
    capability: 'structured',
    required: agent === 'claude' || agent === 'codex',
    schema,
    turns: [prompt],
    options: { tools: [], structured: true },
    verify: {
      structured: { status: 'OK', count: 3 },
    },
  };
}

function imageScenario(agent) {
  const prompt =
    'Look at the attached image and state its dominant color. Write that color to answer.txt and reply with only the color name.';
  const required = false;
  if (agent === 'claude') {
    return {
      name: 'image-input',
      capability: 'image',
      required,
      fixtures: ['image'],
      turns: [prompt],
      options: { tools: readTools, image: true, structured: false },
      verify: {
        textPattern: /red/i,
        file: { name: 'answer.txt', contains: 'red' },
        allowFailedTools: true,
      },
    };
  }
  if (agent === 'codex') {
    return {
      name: 'image-input',
      capability: 'image',
      required,
      fixtures: ['image'],
      turns: [prompt],
      options: { tools: [], image: 'codex' },
      verify: { textPattern: /red/i, file: { name: 'answer.txt', contains: 'red' } },
    };
  }
  return {
    name: 'image-input',
    capability: 'image',
    required,
    fixtures: ['image'],
    turns: [prompt],
    options: { tools: readTools, image: 'file' },
    verify: { textPattern: /red/i, file: { name: 'answer.txt', contains: 'red' } },
  };
}

function longScenario(agent) {
  const files = longContextFiles();
  const turns = [];
  for (let turn = 1; turn < longTurns; turn++) {
    turns.push(longPrompt(turn, files[`context-${String(turn).padStart(2, '0')}.txt`]));
  }
  turns.push(longFinalPrompt(files[`context-${String(longTurns).padStart(2, '0')}.txt`]));
  return {
    name: 'long-session',
    capability: 'compaction',
    required: true,
    fixtures: agent === 'claude' ? ['compaction'] : [],
    files,
    turns,
    forkAt: forkTurn,
    forkPrompt: forkPrompt(),
    options: {
      tools: ['Read', 'Write'],
      compaction: agent,
      thinking: agent === 'pi' ? 'off' : '',
      maxTurns: 24,
    },
    timeout_ms: 1_800_000,
    verify: {
      turnTexts: Array.from({ length: longTurns - 1 }, (_, index) => `TURN_${index + 1}_OK`),
      finalMarkers: Array.from({ length: longTurns }, (_, index) => marker(index + 1)),
      ledgerMarkers: Array.from({ length: longTurns }, (_, index) => marker(index + 1)),
      minCalls: longTurns,
      allowFailedTools: true,
      peakInputTokens: 100_000,
      cumulativeInputTokens: 100_000,
      compaction: true,
      compactionRequired: agent !== 'gemini',
      fork: true,
      forkMarkers: Array.from({ length: forkTurn }, (_, index) => marker(index + 1)),
    },
  };
}

const builders = [
  sessionScenario,
  sessionToolsScenario,
  fixScriptScenario,
  parallelScenario,
  mcpScenario,
  skillScenario,
  commandScenario,
  hookScenario,
  structuredScenario,
  imageScenario,
  reasoningScenario,
  continuationReasoningScenario,
  subagentScenario,
  longScenario,
];

export function scenariosFor(agent) {
  return builders.map((build) => build(agent)).filter(Boolean);
}
