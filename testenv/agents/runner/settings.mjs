// Per-run CLI configuration files. Each scenario writes its settings into its own workspace so no
// run reads or mutates the image home, and the gateway address is the origin the container sees.
export const gatewayOrigin = 'http://host.docker.internal:8080';

export function agySettings(model) {
  return JSON.stringify(
    {
      modelProvider: 'gemini',
      customModelsConfig: {
        customModels: {
          safeagent: {
            modelName: `gemini-api://${model}`,
            label: 'SafeAgent',
            toolFormatterType: 'TOOL_FORMATTER_TYPE_NONE',
          },
        },
      },
    },
    null,
    2,
  );
}
