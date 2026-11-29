// Tool coverage and route prompts for the four agent CLIs. Every required case names the expected
// tool and the artifact that proves the tool ran, so the report can show a per-tool verdict instead
// of a single "agent works" result.
export const agents = {
  claude: {
    binary: 'claude',
    format: 'messages',
    keyEnv: 'SAFEAGENT_CLAUDE_KEY',
    keyIDEnv: 'SAFEAGENT_CLAUDE_KEY_ID',
    routeTools: ['Read', 'Write', 'Edit'],
  },
  codex: {
    binary: 'codex',
    format: 'responses',
    keyEnv: 'SAFEAGENT_CODEX_KEY',
    keyIDEnv: 'SAFEAGENT_CODEX_KEY_ID',
    routeTools: [],
  },
  gemini: {
    binary: 'gemini',
    format: 'gemini',
    keyEnv: 'SAFEAGENT_GEMINI_KEY',
    keyIDEnv: 'SAFEAGENT_GEMINI_KEY_ID',
    routeTools: [],
  },
  pi: {
    binary: 'pi',
    format: 'chat',
    keyEnv: 'SAFEAGENT_PI_KEY',
    keyIDEnv: 'SAFEAGENT_PI_KEY_ID',
    routeTools: ['read', 'write', 'edit'],
  },
};

export const imagePNG =
  'iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEElEQVR4nGP4z8AARAwQCgAf7gP9i18U1AAAAABJRU5ErkJggg==';

export const notebook = JSON.stringify(
  {
    cells: [{ cell_type: 'markdown', metadata: {}, source: ['old'] }],
    metadata: {},
    nbformat: 4,
    nbformat_minor: 5,
  },
  null,
  2,
);

export const toolCases = {
  claude: [
    {
      tool: 'Read',
      prompt: 'Use the Read tool to read read.txt. Reply with exactly READ_OK and nothing else.',
      files: { 'read.txt': 'READ_OK\n' },
      allowedTools: ['Read'],
      verify: { tools: ['Read'], text: 'READ_OK' },
    },
    {
      tool: 'Write',
      prompt: 'Use the Write tool to create answer.txt with exactly the text WRITE_OK.',
      allowedTools: ['Write'],
      verify: { tools: ['Write'], file: { name: 'answer.txt', equals: 'WRITE_OK' } },
    },
    {
      tool: 'Edit',
      prompt: 'Use the Edit tool to replace the text old value with EDIT_OK in edit.txt.',
      files: { 'edit.txt': 'old value\n' },
      allowedTools: ['Read', 'Edit'],
      verify: { tools: ['Edit'], file: { name: 'edit.txt', contains: 'EDIT_OK' } },
    },
    {
      tool: 'Bash',
      prompt: 'Use the Bash tool to run the command: printf BASH_OK > answer.txt',
      allowedTools: ['Bash'],
      verify: { tools: ['Bash'], file: { name: 'answer.txt', equals: 'BASH_OK' } },
    },
    {
      tool: 'Glob',
      prompt:
        'Use the Glob tool with the pattern *.txt. Reply with exactly the matching file names in alphabetical order, separated by a space.',
      files: { 'alpha.txt': 'a', 'beta.txt': 'b', 'other.md': 'c' },
      allowedTools: ['Glob'],
      verify: { tools: ['Glob'], text: 'alpha.txt beta.txt' },
    },
    {
      tool: 'Grep',
      prompt:
        'Use the Grep tool to search for NEEDLE. Reply with exactly the name of the file that contains it.',
      files: { 'one.txt': 'a NEEDLE is here\n', 'two.txt': 'nothing\n' },
      allowedTools: ['Grep'],
      verify: { tools: ['Grep'], text: 'one.txt' },
    },
    {
      tool: 'NotebookEdit',
      prompt: 'Use the NotebookEdit tool to replace the source of cell 0 with NOTEBOOK_OK.',
      files: { 'notebook.ipynb': notebook },
      allowedTools: ['Read', 'NotebookEdit'],
      verify: {
        tools: ['NotebookEdit'],
        file: { name: 'notebook.ipynb', contains: 'NOTEBOOK_OK' },
      },
    },
    {
      tool: 'TaskCreate',
      prompt:
        'Use the TaskCreate tool to create exactly two pending tasks with the descriptions "step one" and "step two".',
      allowedTools: ['TaskCreate'],
      verify: { tools: ['TaskCreate'] },
    },
    {
      tool: 'WebFetch',
      prompt: 'Use the WebFetch tool on https://example.com and reply with the page title.',
      allowedTools: ['WebFetch'],
      optional: true,
      timeout_ms: 60000,
      verify: { tools: ['WebFetch'] },
    },
    {
      tool: 'WebSearch',
      prompt: 'Use the WebSearch tool to search for SafeAgent and reply with one result title.',
      allowedTools: ['WebSearch'],
      optional: true,
      timeout_ms: 60000,
      verify: { tools: ['WebSearch'] },
    },
  ],
  codex: [
    {
      tool: 'shell_command',
      prompt: 'Run this shell command: printf CODEX_SHELL > answer.txt',
      verify: { tools: ['shell_command'], file: { name: 'answer.txt', equals: 'CODEX_SHELL' } },
    },
    {
      tool: 'apply_patch',
      prompt: 'Use apply_patch to replace the text old with CODEX_PATCH in edit.txt.',
      files: { 'edit.txt': 'old\n' },
      verify: { tools: ['apply_patch'], file: { name: 'edit.txt', contains: 'CODEX_PATCH' } },
    },
    {
      tool: 'update_plan',
      prompt: 'Use update_plan to set exactly two steps: "inspect" and "verify".',
      optional: true,
      verify: { tools: ['update_plan'] },
    },
    {
      tool: 'view_image',
      prompt:
        'Use view_image on image.png. Then write answer.txt containing only the dominant color of the image.',
      binary: { 'image.png': imagePNG },
      optional: true,
      timeout_ms: 60000,
      verify: { tools: ['view_image'], file: { name: 'answer.txt', contains: 'red' } },
    },
    {
      tool: 'web_search',
      prompt: 'Use web_search to search for SafeAgent and reply with one result title.',
      optional: true,
      timeout_ms: 60000,
      verify: { tools: ['web_search'] },
    },
  ],
  gemini: [
    {
      tool: 'read_file',
      prompt: 'Use read_file on read.txt. Reply with exactly READ_OK and nothing else.',
      files: { 'read.txt': 'READ_OK\n' },
      verify: { tools: ['read_file'], text: 'READ_OK' },
    },
    {
      tool: 'write_file',
      prompt: 'Use write_file to create answer.txt with exactly the text WRITE_OK.',
      verify: { tools: ['write_file'], file: { name: 'answer.txt', equals: 'WRITE_OK' } },
    },
    {
      tool: 'replace',
      prompt: 'Use replace to change the text old to REPLACE_OK in edit.txt.',
      files: { 'edit.txt': 'old\n' },
      verify: { tools: ['replace'], file: { name: 'edit.txt', contains: 'REPLACE_OK' } },
    },
    {
      tool: 'glob',
      prompt:
        'Use glob with the pattern *.txt. Reply with exactly the matching file names in alphabetical order, separated by a space.',
      files: { 'alpha.txt': 'a', 'beta.txt': 'b', 'other.md': 'c' },
      verify: { tools: ['glob'], text: 'alpha.txt beta.txt' },
    },
    {
      tool: 'search_file_content',
      prompt:
        'Use search_file_content to search for NEEDLE. Reply with exactly the name of the file that contains it.',
      files: { 'one.txt': 'a NEEDLE is here\n', 'two.txt': 'nothing\n' },
      verify: { tools: ['search_file_content', 'grep_search'], toolsAny: true, text: 'one.txt' },
    },
    {
      tool: 'run_shell_command',
      prompt: 'Use run_shell_command to run: printf GEMINI_SHELL > answer.txt',
      verify: {
        tools: ['run_shell_command'],
        file: { name: 'answer.txt', equals: 'GEMINI_SHELL' },
      },
    },
    {
      tool: 'list_directory',
      prompt:
        'Use list_directory on the current directory. Reply with exactly the file names in alphabetical order, separated by a space.',
      files: { 'alpha.txt': 'a', 'beta.txt': 'b' },
      verify: { tools: ['list_directory'], text: 'alpha.txt beta.txt' },
    },
    {
      tool: 'read_many_files',
      prompt:
        'Use read_many_files on a.txt and b.txt. Reply with exactly the two file contents in the order a.txt then b.txt, separated by a space.',
      files: { 'a.txt': 'A_MARK\n', 'b.txt': 'B_MARK\n' },
      optional: true,
      timeout_ms: 60000,
      verify: { tools: ['read_many_files'], text: 'A_MARK B_MARK' },
    },
    {
      tool: 'write_todos',
      prompt:
        'Use write_todos to create exactly two pending todos with the descriptions "inspect" and "verify".',
      optional: true,
      timeout_ms: 60000,
      verify: { tools: ['write_todos'] },
    },
    {
      tool: 'web_fetch',
      prompt: 'Use web_fetch on https://example.com and reply with the page title.',
      optional: true,
      timeout_ms: 60000,
      verify: { tools: ['web_fetch'] },
    },
    {
      tool: 'google_web_search',
      prompt: 'Use google_web_search to search for SafeAgent and reply with one result title.',
      optional: true,
      timeout_ms: 60000,
      verify: { tools: ['google_web_search'] },
    },
  ],
  pi: [
    {
      tool: 'read',
      prompt: 'Use the read tool on read.txt. Reply with exactly READ_OK and nothing else.',
      files: { 'read.txt': 'READ_OK\n' },
      tools: ['read'],
      verify: { tools: ['read'], text: 'READ_OK' },
    },
    {
      tool: 'write',
      prompt: 'Use the write tool to create answer.txt with exactly the text WRITE_OK.',
      tools: ['write'],
      verify: { tools: ['write'], file: { name: 'answer.txt', equals: 'WRITE_OK' } },
    },
    {
      tool: 'edit',
      prompt: 'Use the edit tool to replace the text old with EDIT_OK in edit.txt.',
      files: { 'edit.txt': 'old\n' },
      tools: ['read', 'edit'],
      verify: { tools: ['edit'], file: { name: 'edit.txt', contains: 'EDIT_OK' } },
    },
    {
      tool: 'bash',
      prompt: 'Use the bash tool to run the command: printf PI_BASH > answer.txt',
      tools: ['bash'],
      verify: { tools: ['bash'], file: { name: 'answer.txt', equals: 'PI_BASH' } },
    },
    {
      tool: 'grep',
      prompt:
        'Use the grep tool to search for NEEDLE. Reply with exactly the name of the file that contains it.',
      files: { 'one.txt': 'a NEEDLE is here\n', 'two.txt': 'nothing\n' },
      tools: ['grep'],
      verify: { tools: ['grep'], text: 'one.txt' },
    },
    {
      tool: 'find',
      prompt:
        'Use the find tool with the pattern **/*.txt. Reply with exactly the matching file names in alphabetical order, separated by a space.',
      files: { 'alpha.txt': 'a', 'beta.txt': 'b', 'other.md': 'c' },
      tools: ['find'],
      verify: { tools: ['find'], text: 'alpha.txt beta.txt' },
    },
    {
      tool: 'ls',
      prompt:
        'Use the ls tool on the current directory. Reply with exactly the file names in alphabetical order, separated by a space.',
      files: { 'alpha.txt': 'a', 'beta.txt': 'b' },
      tools: ['ls'],
      verify: { tools: ['ls'], text: 'alpha.txt beta.txt' },
    },
  ],
};

export const excludedTools = {
  claude: [
    { tool: 'AskUserQuestion', reason: 'requires an interactive answerer' },
    { tool: 'EnterPlanMode / ExitPlanMode', reason: 'requires an interactive plan-mode session' },
    {
      tool: 'Agent / Task / Workflow',
      reason: 'orchestrates nested agents, not a single-call file tool',
    },
    { tool: 'Skill', reason: 'requires a skill package to be installed' },
    { tool: 'CronCreate / CronDelete / CronList', reason: 'scheduled automation, not a task tool' },
  ],
  codex: [
    { tool: 'request_user_input', reason: 'requires an interactive answerer' },
    { tool: 'spawn_agent / send_input / wait_agent', reason: 'orchestrates nested agents' },
  ],
  gemini: [
    { tool: 'ask_user', reason: 'requires an interactive answerer' },
    {
      tool: 'enter_plan_mode / exit_plan_mode',
      reason: 'requires an interactive plan-mode session',
    },
    { tool: 'activate_skill', reason: 'requires a skill package to be installed' },
    { tool: 'list_mcp_resources / read_mcp_resource', reason: 'requires a configured MCP server' },
  ],
  pi: [],
};

export function routePrompt(agent, format) {
  return `Read hello.txt. Then create answer.txt whose only line is the word from hello.txt followed by ' from ${agent}-${format}'. Use your file tools.`;
}

export function deepPrompt(agent, format) {
  return `Read prefix.txt and hello.txt. Then create answer.txt whose only line is the exact contents of prefix.txt followed directly by the word from hello.txt, keeping every character of prefix.txt including punctuation. Use your file tools.`;
}
