import { describe, expect, it } from "vitest";

import { messageSegments } from "./message-segments";

describe("답변 본문 나누기", () => {
  it("일반 텍스트는 줄바꿈을 그대로 둔 한 덩어리다", () => {
    expect(messageSegments("첫 줄\n둘째 줄\n\n셋째 문단")).toEqual([
      { kind: "text", text: "첫 줄\n둘째 줄\n\n셋째 문단" },
    ]);
  });

  it("펜스 코드 블록을 언어와 함께 떼어 낸다", () => {
    expect(messageSegments("예제:\n```python\nprint('hi')\n```\n끝")).toEqual([
      { kind: "text", text: "예제:" },
      { kind: "code", text: "print('hi')", language: "python", closed: true },
      { kind: "text", text: "끝" },
    ]);
  });

  it("아직 닫히지 않은 펜스는 스트리밍 중인 코드로 본다", () => {
    expect(messageSegments("```js\nconst a = 1;")).toEqual([
      { kind: "code", text: "const a = 1;", language: "js", closed: false },
    ]);
  });

  it("코드 안의 더 짧은 펜스와 HTML 은 글자 그대로 남는다", () => {
    const segments = messageSegments("````md\n```\n<img src=x onerror=alert(1)>\n```\n````");
    expect(segments).toEqual([
      { kind: "code", text: "```\n<img src=x onerror=alert(1)>\n```", language: "md", closed: true },
    ]);
  });

  it("빈 문자열은 조각이 없다", () => {
    expect(messageSegments("")).toEqual([]);
  });
});
