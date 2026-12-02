// Assistant text is shown as plain text. The only structure recognised is the fenced
// code block, which becomes a monospace block with a copy button. Nothing is ever
// turned into HTML.

export type MessageSegment =
  { kind: "text"; text: string } | { kind: "code"; text: string; language: string; closed: boolean };

const fence = /^ {0,3}(`{3,}|~{3,})\s*([^\s`]*)[^\n]*$/u;

export function messageSegments(content: string): MessageSegment[] {
  const segments: MessageSegment[] = [];
  const lines = content.split("\n");
  let text: string[] = [];
  let code: { marker: string; language: string; lines: string[] } | undefined;
  const pushText = (): void => {
    const value = text.join("\n");
    if (value.trim() !== "") segments.push({ kind: "text", text: value.replace(/^\n+|\n+$/gu, "") });
    text = [];
  };
  for (const line of lines) {
    if (code) {
      const closing = /^ {0,3}(`{3,}|~{3,})\s*$/u.exec(line);
      if (closing?.[1] && closing[1][0] === code.marker[0] && closing[1].length >= code.marker.length) {
        segments.push({ kind: "code", text: code.lines.join("\n"), language: code.language, closed: true });
        code = undefined;
      } else code.lines.push(line);
      continue;
    }
    const opening = fence.exec(line);
    if (opening?.[1]) {
      pushText();
      code = { marker: opening[1], language: (opening[2] ?? "").slice(0, 32), lines: [] };
    } else text.push(line);
  }
  // A fence that is still open is an answer that is still streaming.
  if (code)
    segments.push({ kind: "code", text: code.lines.join("\n"), language: code.language, closed: false });
  else pushText();
  return segments;
}
