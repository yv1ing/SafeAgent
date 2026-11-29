// splitNames turns the free-form name lists used by provider discovery and model import into a
// stable, duplicate-free list.
export function splitNames(text: string): string[] {
  return Array.from(
    new Set(
      text
        .split(/[\n,]+/)
        .map((name) => name.trim())
        .filter((name) => name !== ''),
    ),
  );
}
