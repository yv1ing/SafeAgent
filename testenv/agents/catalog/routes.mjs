// Route and reasoning prompts. The expected file proves the CLI read and wrote through the gateway;
// the model name in the answer proves which route the CLI requested.
export function routePrompt(agent, format) {
  return `Read hello.txt. Then create answer.txt whose only line is the word from hello.txt followed by ' from ${agent}-${format}'. Use your file tools.`;
}

export function deepPrompt() {
  return `Use your shell tool to run this exact command in the current directory: cat prefix.txt hello.txt > answer.txt. Then reply with exactly DONE.`;
}

export const reasoningPuzzle =
  'Work through this arithmetic step by step: 17 * 23 + 19. Then reply with only the final number.';

export function routeAnswer(agent, format) {
  return `bluebird from ${agent}-${format}`;
}
