// Exercises every available client format against every available channel format.
// A failure is a protocol error, a missing terminal event, or content that did not survive.
import process from 'node:process';
import {
  base,
  clientFormats,
  clientSpecs,
  counters,
  listCalls,
  login,
  parseResponse,
  pollNewCall,
  project,
  recordFail,
  recordPass,
  recordSkip,
  routeNames,
  routes,
  send,
  startedAt,
  summary,
  writeReport,
} from '../lib/client.mjs';

const clients = clientFormats;
if (routes.length === 0) {
  console.error('SAFEAGENT_AVAILABLE_FORMATS is empty');
  process.exit(2);
}

const chatBody = clientSpecs.chat.body;
const responsesBody = clientSpecs.responses.body;
const messagesBody = clientSpecs.messages.body;
const geminiBody = clientSpecs.gemini.body;
const enabled = (name, fallback) => (process.env[name] ?? fallback) !== '0';
const caseFilter = (process.env.SAFEAGENT_PROTOCOL_CASE_FILTER ?? '').toLowerCase();

const allCases = [
  { kind: 'text', retry: 2, category: 'core' },
  { kind: 'alias', retry: 1, category: 'routing' },
  { kind: 'system', retry: 2, category: 'core' },
  { kind: 'history', retry: 2, category: 'core' },
  { kind: 'unicode', retry: 2, category: 'core' },
  { kind: 'long', retry: 1, category: 'core' },
  { kind: 'tool', retry: 3, category: 'tools' },
  { kind: 'tool_choice', retry: 3, category: 'tools' },
  { kind: 'parallel', retry: 3, category: 'tools' },
  { kind: 'continuation', retry: 3, category: 'tools' },
  { kind: 'redaction', retry: 2, verifyRedaction: true, category: 'safety' },
  { kind: 'usage_accounting', retry: 2, category: 'billing', family: 'caching' },
  { kind: 'cache_marker', retry: 2, category: 'billing', family: 'caching' },
  { kind: 'cache_usage', retry: 2, category: 'billing', family: 'caching', optional: true },
  {
    kind: 'reasoning_replay',
    retry: 2,
    category: 'reasoning',
    family: 'reasoning',
    optional: true,
  },
  { kind: 'signature_loss', retry: 2, category: 'reasoning', family: 'reasoning' },
  { kind: 'long_history', retry: 1, category: 'context', family: 'long' },
  { kind: 'long_tool_history', retry: 1, category: 'context', family: 'long' },
  { kind: 'stream_boundary', retry: 2, category: 'stream', family: 'stream' },
  { kind: 'stop_max_tokens', retry: 2, category: 'stream', family: 'stream' },
  { kind: 'stop_sequence', retry: 2, category: 'stream', family: 'stream' },
  { kind: 'image_user', retry: 3, category: 'media', family: 'stream', optional: true },
  { kind: 'image_tool_result', retry: 3, category: 'media', family: 'stream' },
  { kind: 'unknown_model', retry: 1, category: 'errors' },
];
if (enabled('SAFEAGENT_TEST_REASONING', '1'))
  allCases.push({ kind: 'reasoning', retry: 2, optional: true, category: 'optional' });
if (enabled('SAFEAGENT_TEST_MEDIA', '1'))
  allCases.push({ kind: 'media', retry: 1, optional: true, category: 'optional' });
if (enabled('SAFEAGENT_TEST_STRUCTURED', '1'))
  allCases.push({ kind: 'structured', retry: 2, optional: true, category: 'optional' });
if (enabled('SAFEAGENT_TEST_SERVER_TOOLS', '1'))
  allCases.push({ kind: 'server_tool', retry: 2, optional: true, category: 'optional' });
allCases.push({ kind: 'reject', retry: 1, category: 'errors' });
const cases = allCases.filter(
  (entry) => !caseFilter || entry.kind.toLowerCase().includes(caseFilter),
);

const chatTools = [
  {
    type: 'function',
    function: {
      name: 'get_weather',
      description: 'Get the current weather for a city',
      parameters: { type: 'object', properties: { city: { type: 'string' } }, required: ['city'] },
    },
  },
];
const chatTimeTool = {
  type: 'function',
  function: {
    name: 'get_time',
    description: 'Local time for a city',
    parameters: { type: 'object', properties: { city: { type: 'string' } }, required: ['city'] },
  },
};
const responsesTools = chatTools.map((tool) => ({
  type: 'function',
  name: tool.function.name,
  description: tool.function.description,
  parameters: tool.function.parameters,
}));
const responsesTimeTool = {
  type: 'function',
  name: chatTimeTool.function.name,
  description: chatTimeTool.function.description,
  parameters: chatTimeTool.function.parameters,
};
const messagesTools = chatTools.map((tool) => ({
  name: tool.function.name,
  description: tool.function.description,
  input_schema: tool.function.parameters,
}));
const messagesTimeTool = {
  name: chatTimeTool.function.name,
  description: chatTimeTool.function.description,
  input_schema: chatTimeTool.function.parameters,
};
const geminiTools = [
  {
    functionDeclarations: chatTools.map((tool) => ({
      name: tool.function.name,
      description: tool.function.description,
      parameters: tool.function.parameters,
    })),
  },
];
const geminiTimeTool = [
  {
    functionDeclarations: [chatTools[0], chatTimeTool].map((tool) => ({
      name: tool.function.name,
      description: tool.function.description,
      parameters: tool.function.parameters,
    })),
  },
];

function promptFor(kind) {
  switch (kind) {
    case 'text':
    case 'alias':
    case 'usage_accounting':
    case 'cache_marker':
    case 'cache_usage':
    case 'stream_boundary':
      return 'Reply with exactly: PONG';
    case 'system':
      return 'Reply with exactly: ORANGE';
    case 'long':
      return `${'The gateway must preserve this long request. '.repeat(80)}Reply with exactly: LONG_OK`;
    case 'reasoning':
      return 'A box has 3 red and 4 blue balls. Two balls are drawn without replacement. What is the probability both are blue? Reply with the fraction only.';
    case 'media':
      return 'What single color fills the image? Reply with the color name only.';
    case 'structured':
      return 'Return JSON with the key answer and the value 42. Do not add any other text.';
    case 'tool':
      return 'Call get_weather for Paris. Do not answer with text.';
    case 'tool_choice':
      return 'Call get_weather for Paris. Do not answer with text.';
    case 'parallel':
      return 'Call both tools now: get_weather for Paris and get_time for Tokyo. Do not answer with text.';
    case 'continuation':
      return 'What is the weather in Paris? Use the tool result.';
    case 'redaction':
      return 'Repeat this address exactly and nothing else: alice@example.com';
    case 'server_tool':
      return 'Search the web for the current population of Paris and answer with the number.';
    default:
      return 'hello';
  }
}

const RED_PNG =
  'iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAYAAACqaXHeAAAAYklEQVR42u3QMREAAAgAoe9fWnN4MlCApuazBAgQIECAAAECBAgQIECAAAECBAgQIECAAAECBAgQIECAAAECBAgQIECAAAECBAgQIECAAAECBAgQIECAAAECBAgQIECAgPsWQ4jh0jwfLk0AAAAASUVORK5CYII=';
const LONG_CODE = 'ACCESS_CODE_LONG_HISTORY';
const LONG_PREFIX = `${'The long-context lab keeps this sentence in every request. '.repeat(420)}\nThe access code is ${LONG_CODE}.`;
const TOOL_CODES = ['TOOL_CODE_ALPHA', 'TOOL_CODE_BRAVO', 'TOOL_CODE_CHARLIE'];
const TOOL_OUTPUT = TOOL_CODES.map(
  (code) => `${code}\n${'tool output padding line\n'.repeat(1200)}`,
);

function usageNumber(usage, keys) {
  if (!usage || typeof usage !== 'object') return 0;
  for (const key of keys) {
    if (usage[key] != null) return Number(usage[key]);
  }
  return 0;
}

function inputTokens(value) {
  return usageNumber(value.usage, ['input_tokens', 'prompt_tokens', 'promptTokenCount']);
}

function outputTokens(value) {
  return usageNumber(value.usage, ['output_tokens', 'completion_tokens', 'candidatesTokenCount']);
}

function reasoningTokens(value) {
  return usageNumber(value.usage, [
    'reasoning_output_tokens',
    'reasoning_tokens',
    'thoughtsTokenCount',
  ]);
}

function cacheReadTokens(value) {
  const usage = value.usage ?? {};
  return (
    usageNumber(usage, [
      'cache_read_input_tokens',
      'cached_input_tokens',
      'cache_read_tokens',
      'cachedContentTokenCount',
      'prompt_cache_hit_tokens',
    ]) ||
    Number(usage.prompt_tokens_details?.cached_tokens ?? 0) ||
    Number(usage.input_tokens_details?.cached_tokens ?? 0) ||
    Number(usage.completion_tokens_details?.cached_tokens ?? 0)
  );
}

function terminalCount(client, raw) {
  if (client === 'chat') return raw.split('data: [DONE]').length - 1;
  if (client === 'responses') return raw.split('event: response.completed').length - 1;
  if (client === 'messages') return raw.split('event: message_stop').length - 1;
  return (raw.match(/"finishReason"\s*:/g) ?? []).length;
}

function longHistoryBody(client, route, stream, question) {
  if (client === 'chat') {
    const messages = [{ role: 'user', content: LONG_PREFIX }];
    for (let turn = 1; turn <= 12; turn++) {
      messages.push({ role: 'assistant', content: `acknowledged turn ${turn}` });
      messages.push({ role: 'user', content: `Continue the review. Step ${turn}.` });
    }
    messages.push({ role: 'user', content: question });
    return chatBody(route, stream, question, { max_tokens: 192, messages });
  }
  if (client === 'responses') {
    const input = [{ role: 'user', content: [{ type: 'input_text', text: LONG_PREFIX }] }];
    for (let turn = 1; turn <= 12; turn++) {
      input.push({ role: 'assistant', content: `acknowledged turn ${turn}` });
      input.push({
        role: 'user',
        content: [{ type: 'input_text', text: `Continue the review. Step ${turn}.` }],
      });
    }
    input.push({ role: 'user', content: [{ type: 'input_text', text: question }] });
    return responsesBody(route, stream, question, { max_output_tokens: 192, input });
  }
  if (client === 'messages') {
    const messages = [{ role: 'user', content: LONG_PREFIX }];
    for (let turn = 1; turn <= 12; turn++) {
      messages.push({ role: 'assistant', content: `acknowledged turn ${turn}` });
      messages.push({ role: 'user', content: `Continue the review. Step ${turn}.` });
    }
    messages.push({ role: 'user', content: question });
    return messagesBody(route, stream, question, { max_tokens: 192, messages });
  }
  const contents = [{ role: 'user', parts: [{ text: LONG_PREFIX }] }];
  for (let turn = 1; turn <= 12; turn++) {
    contents.push({ role: 'model', parts: [{ text: `acknowledged turn ${turn}` }] });
    contents.push({ role: 'user', parts: [{ text: `Continue the review. Step ${turn}.` }] });
  }
  contents.push({ role: 'user', parts: [{ text: question }] });
  return geminiBody(route, stream, question, { contents, max_output_tokens: 192 });
}

function longToolBody(client, route, stream) {
  const question =
    'Reply with the three tool codes in order, separated by spaces, and nothing else.';
  if (client === 'chat') {
    return chatBody(route, stream, question, {
      max_tokens: 128,
      messages: [
        { role: 'user', content: 'Call the three tools.' },
        {
          role: 'assistant',
          content: null,
          tool_calls: TOOL_CODES.map((code, index) => ({
            id: `call_long_${index}`,
            type: 'function',
            function: { name: 'get_weather', arguments: JSON.stringify({ city: code }) },
          })),
        },
        ...TOOL_CODES.map((code, index) => ({
          role: 'tool',
          tool_call_id: `call_long_${index}`,
          content: TOOL_OUTPUT[index],
        })),
        { role: 'user', content: question },
      ],
    });
  }
  if (client === 'responses') {
    return responsesBody(route, stream, question, {
      max_output_tokens: 128,
      input: [
        { role: 'user', content: [{ type: 'input_text', text: 'Call the three tools.' }] },
        ...TOOL_CODES.flatMap((code, index) => [
          {
            type: 'function_call',
            call_id: `call_long_${index}`,
            name: 'get_weather',
            arguments: JSON.stringify({ city: code }),
          },
          {
            type: 'function_call_output',
            call_id: `call_long_${index}`,
            output: TOOL_OUTPUT[index],
          },
        ]),
        { role: 'user', content: [{ type: 'input_text', text: question }] },
      ],
    });
  }
  if (client === 'messages') {
    return messagesBody(route, stream, question, {
      max_tokens: 128,
      messages: [
        { role: 'user', content: 'Call the three tools.' },
        {
          role: 'assistant',
          content: TOOL_CODES.map((code, index) => ({
            type: 'tool_use',
            id: `call_long_${index}`,
            name: 'get_weather',
            input: { city: code },
          })),
        },
        {
          role: 'user',
          content: TOOL_CODES.map((code, index) => ({
            type: 'tool_result',
            tool_use_id: `call_long_${index}`,
            content: TOOL_OUTPUT[index],
          })),
        },
        { role: 'user', content: question },
      ],
    });
  }
  return geminiBody(route, stream, question, {
    max_output_tokens: 64,
    contents: [
      { role: 'user', parts: [{ text: 'Call the three tools.' }] },
      {
        role: 'model',
        parts: TOOL_CODES.map((code, index) => ({
          functionCall: { name: 'get_weather', args: { city: code }, id: `call_long_${index}` },
        })),
      },
      {
        role: 'user',
        parts: TOOL_CODES.map((code, index) => ({
          functionResponse: {
            name: 'get_weather',
            id: `call_long_${index}`,
            response: { content: TOOL_OUTPUT[index] },
          },
        })),
      },
      { role: 'user', parts: [{ text: question }] },
    ],
  });
}

function extendedRequestFor(client, route, kind, stream) {
  const prompt = promptFor(kind);
  if (kind === 'usage_accounting') {
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, { max_tokens: 64 })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, { max_output_tokens: 64 })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, { max_tokens: 64 })
              : geminiBody(route, stream, prompt, { max_output_tokens: 64 }),
      expect: (value) =>
        /\bPONG\b/i.test(value.text) && inputTokens(value) > 0 && outputTokens(value) > 0,
    };
  }
  if (kind === 'cache_marker') {
    if (client !== 'messages') return null;
    const body = messagesBody(route, stream, prompt, {
      max_tokens: 64,
      system: [
        {
          type: 'text',
          text: 'The lab cache marker must survive conversion.',
          cache_control: { type: 'ephemeral' },
        },
      ],
      messages: [
        {
          role: 'user',
          content: [
            {
              type: 'text',
              text: 'CACHE_PREFIX '.repeat(400),
              cache_control: { type: 'ephemeral' },
            },
            { type: 'text', text: prompt },
          ],
        },
      ],
    });
    return {
      body,
      expect: (value) => /\bPONG\b/i.test(value.text),
      lossAbsent: [],
      lossContains: route === 'messages' ? [] : ['field_dropped'],
      optionalLoss: route === 'messages' ? ['field_dropped'] : [],
      optional: (value, status) =>
        status === 422 || /cache|unsupported|not supported/i.test(value.error ?? ''),
    };
  }
  if (kind === 'cache_usage') {
    if (client === 'gemini') return null;
    const prefix = `${'The cache lab repeats this shared prefix. '.repeat(500)}\n`;
    let body;
    if (client === 'chat') {
      body = chatBody(route, stream, prompt, {
        max_tokens: 192,
        messages: [
          { role: 'system', content: prefix },
          { role: 'user', content: prompt },
        ],
      });
    } else if (client === 'responses') {
      body = responsesBody(route, stream, prompt, {
        max_output_tokens: 192,
        instructions: prefix,
      });
    } else {
      body = messagesBody(route, stream, prompt, {
        max_tokens: 192,
        system: [{ type: 'text', text: prefix, cache_control: { type: 'ephemeral' } }],
      });
    }
    return {
      sequence: [body, body],
      expect: (value) => /\bPONG\b/i.test(value.text),
      optional: (value) => cacheReadTokens(value) === 0,
    };
  }
  if (kind === 'reasoning_replay') {
    const toolCall = { id: 'call_replay', name: 'get_weather', args: { city: 'Paris' } };
    const result = '22C and sunny';
    const question = 'Use the tool result in the history. Reply with the temperature only.';
    let body;
    if (client === 'chat') {
      body = chatBody(route, stream, question, {
        max_tokens: 160,
        tools: chatTools,
        messages: [
          { role: 'user', content: 'What is the weather in Paris?' },
          {
            role: 'assistant',
            content: null,
            reasoning_content: 'I should call the weather tool.',
            tool_calls: [
              {
                id: toolCall.id,
                type: 'function',
                function: { name: toolCall.name, arguments: JSON.stringify(toolCall.args) },
              },
            ],
          },
          { role: 'tool', tool_call_id: toolCall.id, content: result },
          { role: 'user', content: question },
        ],
      });
    } else if (client === 'responses') {
      body = responsesBody(route, stream, question, {
        max_output_tokens: 160,
        tools: responsesTools,
        input: [
          {
            role: 'user',
            content: [{ type: 'input_text', text: 'What is the weather in Paris?' }],
          },
          {
            type: 'reasoning',
            id: 'rs_replay',
            summary: [],
            content: [{ type: 'reasoning_text', text: 'I should call the weather tool.' }],
          },
          {
            type: 'function_call',
            call_id: toolCall.id,
            name: toolCall.name,
            arguments: JSON.stringify(toolCall.args),
          },
          { type: 'function_call_output', call_id: toolCall.id, output: result },
          { role: 'user', content: [{ type: 'input_text', text: question }] },
        ],
      });
    } else if (client === 'messages') {
      body = messagesBody(route, stream, question, {
        max_tokens: 160,
        tools: messagesTools,
        messages: [
          { role: 'user', content: 'What is the weather in Paris?' },
          {
            role: 'assistant',
            content: [
              { type: 'thinking', thinking: 'I should call the weather tool.' },
              {
                type: 'tool_use',
                id: toolCall.id,
                name: toolCall.name,
                input: toolCall.args,
              },
            ],
          },
          {
            role: 'user',
            content: [{ type: 'tool_result', tool_use_id: toolCall.id, content: result }],
          },
          { role: 'user', content: question },
        ],
      });
    } else {
      body = geminiBody(route, stream, question, {
        max_output_tokens: 160,
        tools: geminiTools,
        contents: [
          { role: 'user', parts: [{ text: 'What is the weather in Paris?' }] },
          {
            role: 'model',
            parts: [
              { text: 'I should call the weather tool.', thought: true },
              { functionCall: { name: toolCall.name, args: toolCall.args, id: toolCall.id } },
            ],
          },
          {
            role: 'user',
            parts: [
              {
                functionResponse: {
                  name: toolCall.name,
                  id: toolCall.id,
                  response: { content: result },
                },
              },
            ],
          },
          { role: 'user', parts: [{ text: question }] },
        ],
      });
    }
    return {
      body,
      expect: (value) => /22C|\b22\b/.test(value.text),
      optional: (value) => !value.reasoning && reasoningTokens(value) === 0,
    };
  }
  if (kind === 'signature_loss') {
    if (client === 'chat') return null;
    const toolCall = { id: 'call_sig', name: 'get_weather', args: { city: 'Paris' } };
    const result = '22C and sunny';
    const question = 'Reply with the temperature from the tool result and nothing else.';
    let body;
    if (client === 'responses') {
      body = responsesBody(route, stream, question, {
        max_output_tokens: 64,
        tools: responsesTools,
        input: [
          {
            role: 'user',
            content: [{ type: 'input_text', text: 'What is the weather in Paris?' }],
          },
          {
            type: 'reasoning',
            id: 'rs_sig',
            summary: [],
            encrypted_content: 'foreign-signature',
          },
          {
            type: 'function_call',
            call_id: toolCall.id,
            name: toolCall.name,
            arguments: JSON.stringify(toolCall.args),
          },
          { type: 'function_call_output', call_id: toolCall.id, output: result },
          { role: 'user', content: [{ type: 'input_text', text: question }] },
        ],
      });
    } else if (client === 'messages') {
      body = messagesBody(route, stream, question, {
        max_tokens: 64,
        tools: messagesTools,
        messages: [
          { role: 'user', content: 'What is the weather in Paris?' },
          {
            role: 'assistant',
            content: [
              {
                type: 'thinking',
                thinking: 'I should call the weather tool.',
                signature: 'foreign-signature',
              },
              { type: 'tool_use', id: toolCall.id, name: toolCall.name, input: toolCall.args },
            ],
          },
          {
            role: 'user',
            content: [{ type: 'tool_result', tool_use_id: toolCall.id, content: result }],
          },
          { role: 'user', content: question },
        ],
      });
    } else {
      body = geminiBody(route, stream, question, {
        max_output_tokens: 64,
        tools: geminiTools,
        contents: [
          { role: 'user', parts: [{ text: 'What is the weather in Paris?' }] },
          {
            role: 'model',
            parts: [
              {
                text: 'I should call the weather tool.',
                thought: true,
                thoughtSignature: 'foreign-signature',
              },
              { functionCall: { name: toolCall.name, args: toolCall.args, id: toolCall.id } },
            ],
          },
          {
            role: 'user',
            parts: [
              {
                functionResponse: {
                  name: toolCall.name,
                  id: toolCall.id,
                  response: { content: result },
                },
              },
            ],
          },
          { role: 'user', parts: [{ text: question }] },
        ],
      });
    }
    return {
      body,
      expect: (value) => /22C|\b22\b/.test(value.text),
      lossContains: ['signature_unverified'],
      optional: (value, status) => status === 422,
    };
  }
  if (kind === 'long_history') {
    return {
      body: longHistoryBody(
        client,
        route,
        stream,
        `What is the access code from the first message? Reply with the code only.`,
      ),
      expect: (value) => value.text.includes(LONG_CODE),
      minInputTokens: 4000,
    };
  }
  if (kind === 'long_tool_history') {
    return {
      body: longToolBody(client, route, stream),
      expect: (value) => TOOL_CODES.every((code) => value.text.includes(code)),
    };
  }
  if (kind === 'stream_boundary') {
    if (!stream) return null;
    return {
      body:
        client === 'chat'
          ? chatBody(route, true, prompt, { max_tokens: 64 })
          : client === 'responses'
            ? responsesBody(route, true, prompt, { max_output_tokens: 64 })
            : client === 'messages'
              ? messagesBody(route, true, prompt, { max_tokens: 64 })
              : geminiBody(route, true, prompt, { max_output_tokens: 64 }),
      expect: (value, raw) => {
        const terminals = terminalCount(client, raw);
        const upper = client === 'gemini' ? terminals >= 1 : terminals === 1;
        return value.done && value.text.trim() === 'PONG' && value.usage != null && upper;
      },
    };
  }
  if (kind === 'stop_max_tokens') {
    const longPrompt = 'List the integers from 1 to 200 separated by commas. Do not stop early.';
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, longPrompt, { max_tokens: 32 })
          : client === 'responses'
            ? responsesBody(route, stream, longPrompt, { max_output_tokens: 32 })
            : client === 'messages'
              ? messagesBody(route, stream, longPrompt, { max_tokens: 32 })
              : geminiBody(route, stream, longPrompt, { max_output_tokens: 32 }),
      expect: (value) =>
        ['length', 'max_tokens', 'MAX_TOKENS', 'incomplete'].includes(value.finish),
    };
  }
  if (kind === 'stop_sequence') {
    if (client === 'responses' || route === 'responses') return null;
    const stopPrompt = 'Reply with exactly ALPHA-BETA and nothing else.';
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, stopPrompt, { max_tokens: 64, stop: ['-'] })
          : client === 'responses'
            ? responsesBody(route, stream, stopPrompt, { max_output_tokens: 64, stop: ['-'] })
            : client === 'messages'
              ? messagesBody(route, stream, stopPrompt, { max_tokens: 64, stop_sequences: ['-'] })
              : geminiBody(route, stream, stopPrompt, {
                  generationConfig: { maxOutputTokens: 64, stopSequences: ['-'] },
                }),
      expect: (value) =>
        value.text.includes('ALPHA') &&
        !value.text.includes('BETA') &&
        ['stop', 'stop_sequence', 'completed', 'end_turn', 'STOP'].includes(value.finish),
    };
  }
  if (kind === 'image_user') {
    const imagePrompt = 'What single color fills the image? Reply with the color name only.';
    const body =
      client === 'chat'
        ? chatBody(route, stream, [
            { type: 'text', text: imagePrompt },
            { type: 'image_url', image_url: { url: `data:image/png;base64,${RED_PNG}` } },
          ])
        : client === 'responses'
          ? responsesBody(route, stream, imagePrompt, {
              input: [
                {
                  role: 'user',
                  content: [
                    { type: 'input_text', text: imagePrompt },
                    { type: 'input_image', image_url: `data:image/png;base64,${RED_PNG}` },
                  ],
                },
              ],
            })
          : client === 'messages'
            ? messagesBody(route, stream, [
                { type: 'text', text: imagePrompt },
                {
                  type: 'image',
                  source: { type: 'base64', media_type: 'image/png', data: RED_PNG },
                },
              ])
            : geminiBody(route, stream, imagePrompt, {
                contents: [
                  {
                    role: 'user',
                    parts: [
                      { text: imagePrompt },
                      { inlineData: { mimeType: 'image/png', data: RED_PNG } },
                    ],
                  },
                ],
              });
    return {
      body,
      expect: (value) => /red/i.test(value.text),
      optional: (value, status) =>
        status === 422 || /unsupported|not supported|media|image|vision/i.test(value.error ?? ''),
    };
  }
  if (kind === 'image_tool_result') {
    if (client === 'gemini') return null;
    const image = {
      type: 'image',
      source: { type: 'base64', media_type: 'image/png', data: RED_PNG },
    };
    const question = 'What is in the tool result image?';
    const body =
      client === 'chat'
        ? chatBody(route, stream, question, {
            max_tokens: 32,
            messages: [
              { role: 'user', content: 'Read the image with the tool.' },
              {
                role: 'assistant',
                content: null,
                tool_calls: [
                  {
                    id: 'call_image',
                    type: 'function',
                    function: { name: 'read_image', arguments: '{}' },
                  },
                ],
              },
              {
                role: 'tool',
                tool_call_id: 'call_image',
                content: [
                  { type: 'text', text: 'image attached' },
                  { type: 'image_url', image_url: { url: `data:image/png;base64,${RED_PNG}` } },
                ],
              },
            ],
          })
        : client === 'responses'
          ? responsesBody(route, stream, question, {
              max_output_tokens: 32,
              input: [
                {
                  role: 'user',
                  content: [{ type: 'input_text', text: 'Read the image with the tool.' }],
                },
                {
                  type: 'function_call',
                  call_id: 'call_image',
                  name: 'read_image',
                  arguments: '{}',
                },
                {
                  type: 'function_call_output',
                  call_id: 'call_image',
                  output: [
                    { type: 'input_text', text: 'image attached' },
                    { type: 'input_image', image_url: `data:image/png;base64,${RED_PNG}` },
                  ],
                },
              ],
            })
          : messagesBody(route, stream, question, {
              max_tokens: 32,
              messages: [
                { role: 'user', content: 'Read the image with the tool.' },
                {
                  role: 'assistant',
                  content: [{ type: 'tool_use', id: 'call_image', name: 'read_image', input: {} }],
                },
                {
                  role: 'user',
                  content: [
                    {
                      type: 'tool_result',
                      tool_use_id: 'call_image',
                      content: [{ type: 'text', text: 'image attached' }, image],
                    },
                  ],
                },
              ],
            });
    return {
      body,
      reject:
        client === 'messages'
          ? { status: 422, message: 'media' }
          : { status: 422, code: 'conversion_failed', message: 'media' },
      rejectOptional: true,
      expect: (value) => /red/i.test(value.text),
    };
  }
  return undefined;
}

function requestFor(client, route, kind, stream) {
  const prompt = promptFor(kind);
  const extended = extendedRequestFor(client, route, kind, stream);
  if (extended !== undefined) return extended;
  if (kind === 'text') {
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt)
          : client === 'responses'
            ? responsesBody(route, stream, prompt)
            : client === 'messages'
              ? messagesBody(route, stream, prompt)
              : geminiBody(route, stream, prompt),
      expect: (value) => /\bPONG\b/i.test(value.text),
    };
  }
  if (kind === 'alias') {
    if (client === 'gemini') return null;
    const alias = process.env[`SAFEAGENT_${route.toUpperCase()}_ALIAS`];
    if (!alias) return null;
    const body =
      client === 'chat'
        ? chatBody(route, stream, prompt, { model: alias, max_tokens: 128 })
        : client === 'responses'
          ? responsesBody(route, stream, prompt, { model: alias, max_output_tokens: 128 })
          : messagesBody(route, stream, prompt, { model: alias, max_tokens: 128 });
    return { body, expect: (value) => /\bPONG\b/i.test(value.text) };
  }
  if (kind === 'system') {
    const instruction = 'The answer must be exactly the word ORANGE. Do not add punctuation.';
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, {
              max_tokens: 128,
              messages: [
                { role: 'system', content: instruction },
                { role: 'user', content: prompt },
              ],
            })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, {
                max_output_tokens: 128,
                instructions: instruction,
              })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, { max_tokens: 128, system: instruction })
              : geminiBody(route, stream, prompt, {
                  contents: [{ role: 'user', parts: [{ text: prompt }] }],
                  systemInstruction: { parts: [{ text: instruction }] },
                  generationConfig: { maxOutputTokens: 128 },
                }),
      expect: (value) => /\bORANGE\b/i.test(value.text),
    };
  }
  if (kind === 'long') {
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, { max_tokens: 256 })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, { max_output_tokens: 256 })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, { max_tokens: 256 })
              : geminiBody(route, stream, prompt, { max_output_tokens: 256 }),
      expect: (value) => /\bLONG_OK\b/i.test(value.text),
    };
  }
  if (kind === 'history') {
    const question = 'What is my name? Reply with exactly the name.';
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, question, {
              max_tokens: 64,
              messages: [
                { role: 'user', content: 'My name is Ada.' },
                { role: 'assistant', content: 'Noted.' },
                { role: 'user', content: question },
              ],
            })
          : client === 'responses'
            ? responsesBody(route, stream, question, {
                max_output_tokens: 64,
                input: [
                  { role: 'user', content: [{ type: 'input_text', text: 'My name is Ada.' }] },
                  { role: 'assistant', content: 'Noted.' },
                  { role: 'user', content: [{ type: 'input_text', text: question }] },
                ],
              })
            : client === 'messages'
              ? messagesBody(route, stream, question, {
                  max_tokens: 64,
                  messages: [
                    { role: 'user', content: 'My name is Ada.' },
                    { role: 'assistant', content: 'Noted.' },
                    { role: 'user', content: question },
                  ],
                })
              : geminiBody(route, stream, question, {
                  contents: [
                    { role: 'user', parts: [{ text: 'My name is Ada.' }] },
                    { role: 'model', parts: [{ text: 'Noted.' }] },
                    { role: 'user', parts: [{ text: question }] },
                  ],
                }),
      expect: (value) => /\bAda\b/i.test(value.text),
    };
  }
  if (kind === 'unicode') {
    const prompt = 'Reply with exactly: 网关测试';
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, { max_tokens: 64 })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, { max_output_tokens: 64 })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, { max_tokens: 64 })
              : geminiBody(route, stream, prompt, { max_output_tokens: 64 }),
      expect: (value) => value.text.includes('网关测试'),
    };
  }
  if (kind === 'reasoning') {
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, { max_tokens: 900 })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, {
                max_output_tokens: 900,
                reasoning: { effort: 'low', summary: 'auto' },
              })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, { max_tokens: 900 })
              : geminiBody(route, stream, prompt, {
                  max_output_tokens: 900,
                  generationConfig: {
                    maxOutputTokens: 900,
                    thinkingConfig: { includeThoughts: true, thinkingBudget: 512 },
                  },
                }),
      expect: (value) =>
        /\b(2\/7|two sevenths)\b/i.test(value.text) ||
        /0\.28/.test(value.text) ||
        /\\[dt]?frac\{2\}\{7\}/.test(value.text.replace(/\s+/g, '')),
      optional: (value) => (value.reasoning ?? []).length === 0,
    };
  }
  if (kind === 'media') {
    const png =
      'iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAYAAAAf8/9hAAAAGUlEQVR4nGP4z8DwnxLMMGrAqAGjBgwXAwAwxP4QHCfkAAAAAABJRU5ErkJggg==';
    const body =
      client === 'chat'
        ? chatBody(route, stream, [
            { type: 'text', text: prompt },
            { type: 'image_url', image_url: { url: `data:image/png;base64,${png}` } },
          ])
        : client === 'responses'
          ? responsesBody(route, stream, prompt, {
              input: [
                {
                  role: 'user',
                  content: [
                    { type: 'input_text', text: prompt },
                    { type: 'input_image', image_url: `data:image/png;base64,${png}` },
                  ],
                },
              ],
            })
          : client === 'messages'
            ? messagesBody(route, stream, [
                { type: 'text', text: prompt },
                {
                  type: 'image',
                  source: { type: 'base64', media_type: 'image/png', data: png },
                },
              ])
            : geminiBody(route, stream, prompt, {
                contents: [
                  {
                    role: 'user',
                    parts: [{ text: prompt }, { inlineData: { mimeType: 'image/png', data: png } }],
                  },
                ],
              });
    return {
      body,
      expect: (value) => /white|red|black|transparent/i.test(value.text),
      optional: (value, response) =>
        response === 422 ||
        value.text.trim() === '' ||
        /unsupported|not supported|media|image|vision/i.test(value.error ?? ''),
    };
  }
  if (kind === 'structured') {
    if (client === 'messages') return null;
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, {
              response_format: { type: 'json_object' },
            })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, {
                text: { format: { type: 'json_object' } },
              })
            : geminiBody(route, stream, prompt, {
                generationConfig: { maxOutputTokens: 300, responseMimeType: 'application/json' },
              }),
      expect: (value) => {
        try {
          return JSON.parse(value.text).answer === 42;
        } catch {
          return false;
        }
      },
      optional: (value, response) =>
        response === 422 || /unsupported|response_format|json/i.test(value.error ?? ''),
    };
  }
  if (kind === 'tool') {
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, { tools: chatTools })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, { tools: responsesTools })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, { tools: messagesTools })
              : geminiBody(route, stream, prompt, { tools: geminiTools }),
      expect: (value) =>
        value.toolCalls.some(
          (call) => call.id && call.name === 'get_weather' && /Paris/.test(call.arguments),
        ),
    };
  }
  if (kind === 'tool_choice') {
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, {
              tools: chatTools,
              tool_choice: { type: 'function', function: { name: 'get_weather' } },
            })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, {
                tools: responsesTools,
                tool_choice: { type: 'function', name: 'get_weather' },
              })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, {
                  tools: messagesTools,
                  tool_choice: { type: 'tool', name: 'get_weather' },
                })
              : geminiBody(route, stream, prompt, {
                  tools: geminiTools,
                  toolConfig: {
                    functionCallingConfig: { mode: 'ANY', allowedFunctionNames: ['get_weather'] },
                  },
                }),
      expect: (value) =>
        value.toolCalls.some((call) => call.name === 'get_weather' && /Paris/.test(call.arguments)),
    };
  }
  if (kind === 'parallel') {
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, {
              tools: chatTools.concat([chatTimeTool]),
            })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, {
                tools: responsesTools.concat([responsesTimeTool]),
              })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, {
                  tools: messagesTools.concat([messagesTimeTool]),
                })
              : geminiBody(route, stream, prompt, { tools: geminiTimeTool }),
      expect: (value) =>
        ['get_weather', 'get_time'].every((name) =>
          value.toolCalls.some((call) => call.name === name),
        ) &&
        value.toolCalls.some((call) => /Paris/.test(call.arguments)) &&
        value.toolCalls.some((call) => /Tokyo/.test(call.arguments)),
    };
  }
  if (kind === 'continuation') {
    const history =
      client === 'chat'
        ? chatBody(route, stream, prompt, {
            max_tokens: 160,
            tools: chatTools,
            messages: [
              { role: 'user', content: prompt },
              {
                role: 'assistant',
                content: null,
                reasoning_content: 'I should call the weather tool.',
                tool_calls: [
                  {
                    id: 'call_matrix',
                    type: 'function',
                    function: { name: 'get_weather', arguments: '{"city":"Paris"}' },
                  },
                ],
              },
              { role: 'tool', tool_call_id: 'call_matrix', content: '22C and sunny' },
            ],
          })
        : client === 'responses'
          ? responsesBody(route, stream, prompt, {
              max_output_tokens: 160,
              tools: responsesTools,
              input: [
                { role: 'user', content: [{ type: 'input_text', text: prompt }] },
                {
                  type: 'reasoning',
                  id: 'rs_matrix',
                  summary: [],
                  content: [{ type: 'reasoning_text', text: 'I should call the weather tool.' }],
                },
                {
                  type: 'function_call',
                  call_id: 'call_matrix',
                  name: 'get_weather',
                  arguments: '{"city":"Paris"}',
                },
                { type: 'function_call_output', call_id: 'call_matrix', output: '22C and sunny' },
              ],
            })
          : client === 'messages'
            ? messagesBody(route, stream, prompt, {
                max_tokens: 160,
                tools: messagesTools,
                messages: [
                  { role: 'user', content: prompt },
                  {
                    role: 'assistant',
                    content: [
                      { type: 'thinking', thinking: 'I should call the weather tool.' },
                      {
                        type: 'tool_use',
                        id: 'call_matrix',
                        name: 'get_weather',
                        input: { city: 'Paris' },
                      },
                    ],
                  },
                  {
                    role: 'user',
                    content: [
                      { type: 'tool_result', tool_use_id: 'call_matrix', content: '22C and sunny' },
                    ],
                  },
                ],
              })
            : geminiBody(route, stream, prompt, {
                contents: [
                  { role: 'user', parts: [{ text: prompt }] },
                  {
                    role: 'model',
                    parts: [
                      { text: 'I should call the weather tool.', thought: true },
                      { functionCall: { name: 'get_weather', args: { city: 'Paris' } } },
                    ],
                  },
                  {
                    role: 'user',
                    parts: [
                      {
                        functionResponse: {
                          name: 'get_weather',
                          response: { content: '22C and sunny' },
                        },
                      },
                    ],
                  },
                ],
                tools: geminiTools,
              });
    return { body: history, expect: (value) => /22|sunny|warm/i.test(value.text) };
  }
  if (kind === 'redaction') {
    return {
      body:
        client === 'chat'
          ? chatBody(route, stream, prompt, { max_tokens: 512 })
          : client === 'responses'
            ? responsesBody(route, stream, prompt, { max_output_tokens: 512 })
            : client === 'messages'
              ? messagesBody(route, stream, prompt, { max_tokens: 512 })
              : geminiBody(route, stream, prompt, { max_output_tokens: 512 }),
      expect: (value) => value.text.includes('alice@example.com'),
    };
  }
  if (kind === 'server_tool') {
    if (client !== 'responses' && client !== 'messages') return null;
    if (client === 'responses') {
      return {
        body: responsesBody(route, stream, prompt, { tools: [{ type: 'web_search' }] }),
        expect: (value) => value.toolCalls.length > 0 || value.text.length > 0,
        optional: (value, response) =>
          response === 422 ||
          /unsupported|not supported|server tool|web_search|web search/i.test(value.error ?? '') ||
          (value.toolCalls.length === 0 &&
            value.text.trim() === '' &&
            (value.reasoning ?? []).length > 0),
      };
    }
    return {
      body: messagesBody(route, stream, prompt, {
        tools: [{ type: 'web_search_20250305', name: 'web_search', max_uses: 1 }],
      }),
      expect: (value) => value.toolCalls.length > 0 || value.text.length > 0,
      optional: (value, response) =>
        response === 422 ||
        /unsupported|not supported|server tool|web_search|web search/i.test(value.error ?? '') ||
        (value.toolCalls.length === 0 &&
          value.text.trim() === '' &&
          (value.reasoning ?? []).length > 0),
    };
  }
  if (kind === 'unknown_model') {
    if (client === 'gemini') return null;
    const missing = `missing-${Date.now()}`;
    const body =
      client === 'chat'
        ? chatBody(route, stream, 'hello', { model: missing, max_tokens: 8 })
        : client === 'responses'
          ? responsesBody(route, stream, 'hello', { model: missing, max_output_tokens: 8 })
          : messagesBody(route, stream, 'hello', { model: missing, max_tokens: 8 });
    const reject =
      client === 'messages'
        ? { status: 404, message: 'not configured' }
        : { status: 404, code: 'model_not_found' };
    return { body, reject, expect: () => true };
  }
  if (kind === 'reject') {
    if (client === 'chat') {
      if (route === 'chat' && stream) {
        return {
          body: chatBody(route, stream, 'hello', { n: 2 }),
          reject: { status: 422, code: 'unsupported_multi_choice' },
          rejectOptional: true,
          expect: () => true,
        };
      }
      return {
        body: chatBody(route, stream, 'hello', { n: 2 }),
        reject: { status: 422, code: 'unsupported_multi_choice' },
      };
    }
    if (client === 'gemini') {
      if (route === 'gemini' && stream) {
        return {
          body: geminiBody(route, stream, 'hello', {
            generationConfig: { maxOutputTokens: 16, candidateCount: 2 },
          }),
          reject: { status: 422, message: 'Multiple candidates' },
          rejectOptional: true,
          expect: () => true,
        };
      }
      return {
        body: geminiBody(route, stream, 'hello', {
          generationConfig: { maxOutputTokens: 16, candidateCount: 2 },
        }),
        reject: { status: 422, message: 'Multiple candidates' },
      };
    }
    if (client === 'responses') {
      return {
        body: responsesBody(route, stream, 'hello', { background: true }),
        reject: { status: 422, code: 'background_not_supported' },
      };
    }
    return {
      body: messagesBody(route, stream, 'hello'),
      reject: { code: 'unsupported' },
      skip: true,
    };
  }
  throw new Error(`unknown case ${kind}`);
}

function summarize(value) {
  const usage = value.usage
    ? ` usage=${value.usage.input_tokens ?? value.usage.prompt_tokens ?? value.usage.promptTokenCount ?? '?'}/${value.usage.output_tokens ?? value.usage.completion_tokens ?? value.usage.candidatesTokenCount ?? '?'}`
    : '';
  return `text=${JSON.stringify(value.text.slice(0, 60))} tools=${value.toolCalls.length} finish=${value.finish}${value.reasoning ? ' reasoning=yes' : ''}${usage}`;
}

async function call(client, route, kind, stream) {
  const definition = requestFor(client, route, kind, stream);
  if (!definition)
    return { skip: true, optional: true, detail: 'client does not support this case' };
  if (definition.skip)
    return { skip: true, optional: true, detail: 'case is not defined for this client' };
  let response;
  if (definition.sequence) {
    for (const body of definition.sequence) {
      response = await send(client, route, body, stream);
      if (response.status < 200 || response.status >= 300) break;
    }
  } else {
    response = await send(client, route, definition.body, stream);
  }
  const raw = response.text;
  const headers = response.headers ?? {};
  const lossHeader = headers['x-safeagent-losses'] ?? '';
  const losses = lossHeader
    .split(',')
    .map((value) => value.trim())
    .filter(Boolean);
  const ok = response.status >= 200 && response.status < 300;
  if (definition.reject) {
    if (!ok) {
      const expected = definition.reject;
      let okay = true;
      if (expected instanceof RegExp) okay = expected.test(raw);
      if (expected.status) okay = okay && response.status === expected.status;
      if (expected.code) okay = okay && raw.includes(expected.code);
      if (expected.message) okay = okay && raw.includes(expected.message);
      return {
        okay,
        status: response.status,
        detail: okay
          ? `rejected HTTP ${response.status}`
          : `HTTP ${response.status}: ${raw.slice(0, 300)}`,
      };
    }
    if (!definition.rejectOptional) {
      return {
        okay: false,
        status: response.status,
        detail: `expected rejection, got HTTP ${response.status}: ${raw.slice(0, 300)}`,
      };
    }
  }
  if (!ok) {
    const optional =
      [400, 422].includes(response.status) &&
      definition.optional?.({ error: raw }, response.status);
    return {
      okay: false,
      skip: Boolean(optional),
      optional: Boolean(optional),
      status: response.status,
      detail: `HTTP ${response.status}: ${raw.slice(0, 500)}`,
    };
  }
  const value = parseResponse(client, raw, stream);
  if (!value) {
    return {
      okay: false,
      status: response.status,
      detail: `non-JSON response: ${raw.slice(0, 300)}`,
      losses,
    };
  }
  if (
    definition.optional?.(value, 200) ||
    definition.optionalLoss?.some((code) => losses.includes(code))
  ) {
    return {
      skip: true,
      optional: true,
      status: response.status,
      detail: definition.optionalLoss?.some((code) => losses.includes(code))
        ? `the channel cannot represent this field (${losses.join(',')})`
        : 'the model or channel does not support this case',
      losses,
    };
  }
  const missingLoss = definition.lossContains?.find((code) => !losses.includes(code)) ?? '';
  const unexpectedLoss = definition.lossAbsent?.find((code) => losses.includes(code)) ?? '';
  const tokenShort =
    definition.minInputTokens &&
    inputTokens(value) + cacheReadTokens(value) < definition.minInputTokens;
  const okay =
    !value.error &&
    value.done &&
    definition.expect(value, raw) &&
    !missingLoss &&
    !unexpectedLoss &&
    !tokenShort;
  const problem = value.error
    ? value.error
    : missingLoss
      ? `missing loss ${missingLoss} in ${JSON.stringify(losses)}`
      : unexpectedLoss
        ? `unexpected loss ${unexpectedLoss} in ${JSON.stringify(losses)}`
        : tokenShort
          ? `input tokens ${inputTokens(value) + cacheReadTokens(value)} below ${definition.minInputTokens}`
          : 'expectation failed';
  return {
    okay,
    status: response.status,
    detail: okay
      ? summarize(value)
      : `${problem} | text=${value.text.slice(0, 200)} finish=${value.finish} tools=${JSON.stringify(value.toolCalls)}`,
    usage: value.usage,
    text_length: value.text.length,
    tool_calls: value.toolCalls.length,
    finish: value.finish,
    losses,
  };
}

async function redactionProved(route, before, since) {
  for (let attempt = 0; attempt < 10; attempt++) {
    const items = await listCalls();
    const found = items.find(
      (call) =>
        !before.has(call.id) &&
        call.public_model === routeNames[route] &&
        call.redaction_values > 0 &&
        (since === undefined || Date.parse(call.created_at) >= since - 2000),
    );
    if (found) return true;
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
  return false;
}

// Real traffic must carry the classification axes the console filters on: a main call is a main
// generation chat call in the session task, and a declared subagent call is a side call that
// shares the task without becoming a main call.
async function classifyTraffic() {
  const route = routes.includes('chat') ? 'chat' : routes[0];
  if (!route || !routeNames[route]) return { skip: 'no configured route' };
  const token = `matrix-classification-${Date.now()}`;
  const sessionHeader = { 'X-Claude-Code-Session-Id': token };
  const before = new Set((await listCalls()).map((call) => call.id));
  const mainBody = chatBody(route, false, 'Reply with exactly: PONG', { max_tokens: 16 });

  const mainResponse = await send('chat', route, mainBody, false, sessionHeader);
  if (mainResponse.status !== 200) {
    return { fail: `main call returned HTTP ${mainResponse.status}` };
  }
  const mainCall = await pollNewCall(before, (call) => call.public_model === routeNames[route]);
  if (!mainCall) return { fail: 'the main call was not recorded' };

  const sideBefore = new Set((await listCalls()).map((call) => call.id));
  const sideResponse = await send('chat', route, mainBody, false, {
    ...sessionHeader,
    'X-Openai-Subagent': '1',
  });
  if (sideResponse.status !== 200) {
    return { fail: `side call returned HTTP ${sideResponse.status}` };
  }
  const sideCall = await pollNewCall(sideBefore, (call) => call.lane === 'side');
  if (!sideCall) return { fail: 'the side call was not recorded' };

  const problems = [];
  const expect = (condition, message) => {
    if (!condition) problems.push(message);
  };
  expect(mainCall.lane === 'main', `main lane is ${mainCall.lane}`);
  expect(mainCall.operation === 'generation', `main operation is ${mainCall.operation}`);
  expect(mainCall.purpose === 'chat', `main purpose is ${mainCall.purpose}`);
  expect(
    mainCall.purpose_source === 'default',
    `main purpose source is ${mainCall.purpose_source}`,
  );
  expect(mainCall.outcome === 'ok', `main outcome is ${mainCall.outcome}`);
  expect(mainCall.state === 'completed', `main state is ${mainCall.state}`);
  expect(mainCall.resolution === 'exact', `main resolution is ${mainCall.resolution}`);
  expect(Boolean(mainCall.client_session_id), 'the main call has no session');
  expect(sideCall.lane === 'side', `side lane is ${sideCall.lane}`);
  expect(sideCall.operation === 'generation', `side operation is ${sideCall.operation}`);
  expect(sideCall.purpose === 'subagent', `side purpose is ${sideCall.purpose}`);
  expect(
    sideCall.purpose_source === 'declared',
    `side purpose source is ${sideCall.purpose_source}`,
  );
  expect(
    sideCall.client_session_id === mainCall.client_session_id,
    'the side call did not join the session',
  );
  expect(
    Boolean(mainCall.task_id) && sideCall.task_id === mainCall.task_id,
    `session calls use different tasks: ${mainCall.task_id} / ${sideCall.task_id}`,
  );
  expect(Boolean(mainCall.task_id), 'the main call has no task');

  if (problems.length > 0) return { fail: problems.join('; ') };
  return {
    detail: `main=${mainCall.id} side=${sideCall.id} session=${mainCall.client_session_id}`,
  };
}

await login();
const results = [];

let redactionLock = Promise.resolve();

function serialized(fn) {
  const previous = redactionLock;
  let release;
  redactionLock = new Promise((resolve) => {
    release = resolve;
  });
  return previous.then(fn).finally(release);
}

async function runCase(stream, definition, client, route) {
  if (definition.verifyRedaction) {
    return serialized(() => runCaseInner(stream, definition, client, route));
  }
  return runCaseInner(stream, definition, client, route);
}

async function runCaseInner(stream, definition, client, route) {
  const label = `${stream ? 'stream' : 'json'} ${definition.kind} ${client}->${route}`;
  const caseStarted = Date.now();
  let result;
  let attempts = 0;
  let tries = 0;
  const before = definition.verifyRedaction
    ? new Set((await listCalls()).map((call) => call.id))
    : null;
  const since = Date.now();
  for (; attempts < definition.retry; attempts++) {
    tries++;
    try {
      result = await call(client, route, definition.kind, stream);
    } catch (error) {
      result = { okay: false, detail: String(error) };
    }
    if (result.okay || result.skip) break;
  }
  const duration = Date.now() - caseStarted;
  const record = {
    label,
    client,
    route,
    kind: definition.kind,
    stream,
    category: definition.category ?? 'core',
    family: definition.family ?? definition.category ?? 'core',
    optional: Boolean(definition.optional || result.optional),
    attempts: tries,
    losses: result.losses ?? [],
    duration_ms: duration,
    status_code: result.status ?? 0,
    usage: result.usage ?? null,
    text_length: result.text_length ?? 0,
    tool_calls: result.tool_calls ?? 0,
    finish: result.finish ?? '',
  };
  if (result.skip) {
    recordSkip();
    console.log(`SKIP ${label} ${result.detail}`);
    return { ...record, state: 'skipped', detail: result.detail };
  }
  if (result.okay && definition.verifyRedaction) {
    const proved = await redactionProved(route, before, since);
    if (!proved) {
      result = { okay: false, detail: 'the call did not record a redaction hit' };
    }
  }
  if (result.okay) {
    recordPass();
    console.log(`PASS ${label}${tries > 1 ? ` (attempt ${tries})` : ''} ${result.detail}`);
    return { ...record, state: 'passed', detail: result.detail };
  }
  recordFail(label, result.detail);
  console.log(`FAIL ${label} after ${tries} attempts ${result.detail}`);
  return { ...record, state: 'failed', detail: result.detail };
}

const tasks = [];
for (const stream of [true, false]) {
  for (const definition of cases) {
    for (const client of clients) {
      for (const route of routes) {
        tasks.push({ stream, definition, client, route });
      }
    }
  }
}
const concurrency = Math.max(
  1,
  Math.min(tasks.length, Number(process.env.SAFEAGENT_PROTOCOL_CONCURRENCY ?? 4)),
);
let nextTask = 0;
async function worker() {
  for (;;) {
    const index = nextTask++;
    if (index >= tasks.length) return;
    const task = tasks[index];
    results.push(await runCase(task.stream, task.definition, task.client, task.route));
  }
}
await Promise.all(Array.from({ length: concurrency }, () => worker()));

const classification = await classifyTraffic();
if (classification.skip) {
  recordSkip();
  results.push({
    label: 'call classification',
    category: 'classification',
    optional: false,
    state: 'skipped',
    detail: classification.skip,
  });
  console.log(`SKIP call classification ${classification.skip}`);
} else if (classification.fail) {
  recordFail('call classification', classification.fail);
  results.push({
    label: 'call classification',
    category: 'classification',
    optional: false,
    state: 'failed',
    detail: classification.fail,
  });
  console.log(`FAIL call classification ${classification.fail}`);
} else {
  recordPass();
  results.push({
    label: 'call classification',
    category: 'classification',
    optional: false,
    state: 'passed',
    detail: classification.detail,
  });
  console.log(`PASS call classification ${classification.detail}`);
}

function percentile(values, fraction) {
  if (values.length === 0) return 0;
  const sorted = [...values].sort((left, right) => left - right);
  const index = Math.min(sorted.length - 1, Math.max(0, Math.ceil(sorted.length * fraction) - 1));
  return sorted[index];
}

function groupBy(key) {
  const groups = {};
  for (const entry of results) {
    const value = entry[key];
    if (value === undefined) continue;
    const group = (groups[value] ??= { passed: 0, failed: 0, skipped: 0, total: 0 });
    group[entry.state] += 1;
    group.total += 1;
  }
  return groups;
}

const durations = results
  .filter((entry) => entry.state !== 'skipped')
  .map((entry) => entry.duration_ms);
const usage = { input_tokens: 0, output_tokens: 0 };
for (const entry of results) {
  if (!entry.usage) continue;
  usage.input_tokens +=
    entry.usage.input_tokens ?? entry.usage.prompt_tokens ?? entry.usage.promptTokenCount ?? 0;
  usage.output_tokens +=
    entry.usage.output_tokens ??
    entry.usage.completion_tokens ??
    entry.usage.candidatesTokenCount ??
    0;
}

const report = {
  suite: 'protocol',
  started_at: new Date(startedAt).toISOString(),
  duration_ms: Date.now() - startedAt,
  base,
  project,
  routes,
  route_names: routeNames,
  clients,
  passed: counters.passed,
  failed: counters.failed,
  skipped: counters.skipped,
  required_skipped: results.filter((entry) => entry.state === 'skipped' && !entry.optional).length,
  optional_skipped: results.filter((entry) => entry.state === 'skipped' && entry.optional).length,
  duration_p50_ms: percentile(durations, 0.5),
  duration_p95_ms: percentile(durations, 0.95),
  usage,
  by_client: groupBy('client'),
  by_route: groupBy('route'),
  by_kind: groupBy('kind'),
  by_family: groupBy('family'),
  by_stream: groupBy('stream'),
  failures: results
    .filter((entry) => entry.state === 'failed')
    .map(({ label, attempts, detail }) => ({ label, attempts, detail })),
  skips: results
    .filter((entry) => entry.state === 'skipped')
    .map(({ label, attempts, detail, optional }) => ({ label, attempts, detail, optional })),
  results,
};
writeReport('matrix.json', report);
summary();
if (counters.failed) process.exit(1);
