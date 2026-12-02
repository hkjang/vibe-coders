import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  controlledStream,
  currentAddress,
  jsonResponse,
  renderConsole,
  useEnglish,
  useKorean,
} from "@/features/console/docs/console-test-support";
import { mockApi } from "@/test/api";

import { PlaygroundPage } from "./PlaygroundPage";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => testAuth({ role: "developer", scopes: ["chat:completion"], user: { id: "usr_1" } }),
  };
});
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() } }));

const catalog = {
  can_chat: true,
  reason: "",
  default_model: "public-balanced",
  models: [
    { id: "public-fast", provider: "공개 공급자", price: null, tags: [] },
    {
      id: "public-balanced",
      provider: "공개 공급자",
      price: { input_krw_per_1m: 1500, output_krw_per_1m: 6000, cached_input_krw_per_1m: 150 },
      tags: ["추천"],
    },
  ],
  keys: [
    { key_id: "key_1", name: "노트북", prefix: "vc_sk_ab" },
    { key_id: "key_2", name: "서버", prefix: "vc_sk_cd" },
  ],
};

const originalFetch = globalThis.fetch;
beforeEach(() => {
  useKorean();
});
afterEach(() => {
  globalThis.fetch = originalFetch;
  vi.restoreAllMocks();
});

function open(route = "/console/playground", data: unknown = catalog) {
  const api = mockApi({ "GET /me/playground/models": () => data });
  const view = renderConsole(<PlaygroundPage />, "my.playground", { route });
  return { api, ...view };
}

function mockStreams(...responses: Response[]) {
  const fetch = vi.fn<(input: RequestInfo | URL, init?: RequestInit) => Promise<Response>>(async () => {
    const next = responses.shift();
    if (!next) throw new Error("unexpected stream request");
    return next;
  });
  globalThis.fetch = fetch;
  return fetch;
}

const bodyOf = (fetch: ReturnType<typeof mockStreams>, call = 0): Record<string, unknown> =>
  JSON.parse(String(fetch.mock.calls[call]?.[1]?.body)) as Record<string, unknown>;

async function type(text: string) {
  const box = await screen.findByRole("textbox", { name: "메시지" });
  await userEvent.type(box, text);
  return box;
}

describe("플레이그라운드", () => {
  it("기본 모델과 단가를 보여 주고 빈 대화 상태로 시작한다", async () => {
    open();
    expect(await screen.findByRole("heading", { name: "무엇이든 물어보세요." })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "모델" })).toHaveValue("public-balanced");
    expect(screen.getByText(/1M 토큰당 입력 ₩1,500 · 출력 ₩6,000/u)).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "API 키" })).toHaveValue("");
    expect(screen.getByRole("button", { name: "보내기" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "대화 지우기" })).toBeDisabled();
  });

  it("메시지를 보내면 토큰이 도착하는 대로 보이고, 끝나면 지표와 로그 링크가 붙는다", async () => {
    const stream = controlledStream();
    const fetch = mockStreams(stream.response);
    open();
    await type("안녕하세요{Enter}");
    expect(await screen.findByText("안녕하세요")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "메시지" })).toHaveValue("");
    expect(await screen.findByRole("button", { name: "답변 중지" })).toBeInTheDocument();
    expect(bodyOf(fetch)).toEqual({
      model: "public-balanced",
      messages: [{ role: "user", content: "안녕하세요" }],
      temperature: 0.7,
      top_p: 1,
      max_tokens: 1024,
    });

    await act(async () => {
      stream.token("반갑");
    });
    expect(await screen.findByText("반갑")).toBeInTheDocument();
    await act(async () => {
      stream.token("습니다.");
      stream.usage(9, 4);
      stream.done();
    });
    expect(await screen.findByText("반갑습니다.")).toBeInTheDocument();
    const metrics = await screen.findByText(/입력 9 · 출력 4/u);
    expect(metrics).toBeInTheDocument();
    expect(screen.getByText("응답 시간")).toBeInTheDocument();
    expect(screen.getByText("첫 토큰")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "로그에서 보기" })).toHaveAttribute(
      "href",
      "/console/logs?q=req_stream_1",
    );
    expect(screen.getByRole("button", { name: "보내기" })).toBeInTheDocument();
    // Nothing of the conversation is persisted.
    expect(JSON.stringify(window.localStorage)).not.toContain("안녕하세요");
    expect(JSON.stringify(window.sessionStorage)).not.toContain("반갑습니다");
  });

  it("시스템 프롬프트와 설정값, 고른 키가 요청에 실리고 기본값으로 되돌릴 수 있다", async () => {
    const stream = controlledStream();
    const fetch = mockStreams(stream.response);
    open("/console/playground?model=public-fast&api_key_id=key_2");
    expect(await screen.findByRole("combobox", { name: "모델" })).toHaveValue("public-fast");
    expect(screen.getByText("단가 정보 없음")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "API 키" })).toHaveValue("key_2");
    await userEvent.type(screen.getByRole("textbox", { name: "시스템 프롬프트" }), "짧게 답해");
    fireEvent.change(screen.getByRole("slider", { name: "온도 (temperature)" }), {
      target: { value: "0.2" },
    });
    fireEvent.change(screen.getByRole("spinbutton", { name: "최대 출력 토큰" }), {
      target: { value: "256" },
    });
    await type("질문{Enter}");
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
    expect(bodyOf(fetch)).toEqual({
      model: "public-fast",
      messages: [{ role: "user", content: "질문" }],
      system: "짧게 답해",
      temperature: 0.2,
      top_p: 1,
      max_tokens: 256,
      key_id: "key_2",
    });
    await act(async () => {
      stream.done();
    });
    await userEvent.click(screen.getByRole("button", { name: "기본값으로" }));
    expect(screen.getByRole("textbox", { name: "시스템 프롬프트" })).toHaveValue("");
    expect(screen.getByRole("spinbutton", { name: "최대 출력 토큰" })).toHaveValue(1024);
  });

  it("모델과 키 선택은 주소에 남고, 목록에 없는 주소 값은 무시한다", async () => {
    open("/console/playground?model=unknown-model&api_key_id=someone-elses");
    const model = await screen.findByRole("combobox", { name: "모델" });
    expect(model).toHaveValue("public-balanced");
    expect(screen.getByRole("combobox", { name: "API 키" })).toHaveValue("");
    await userEvent.selectOptions(model, "public-fast");
    expect(model).toHaveValue("public-fast");
    expect(currentAddress()).toBe("/console/playground?model=public-fast&api_key_id=someone-elses");
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "API 키" }), "key_1");
    expect(screen.getByRole("combobox", { name: "API 키" })).toHaveValue("key_1");
    expect(currentAddress()).toBe("/console/playground?model=public-fast&api_key_id=key_1");
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "API 키" }), "");
    expect(currentAddress()).toBe("/console/playground?model=public-fast");
  });

  it("Shift+Enter 는 줄을 바꾸고, 한글 조합 중의 Enter 는 보내지 않는다", async () => {
    const fetch = mockStreams();
    open();
    const box = await type("첫 줄{Shift>}{Enter}{/Shift}둘째 줄");
    expect(box).toHaveValue("첫 줄\n둘째 줄");
    fireEvent.compositionStart(box);
    fireEvent.keyDown(box, { key: "Enter", isComposing: true });
    fireEvent.keyDown(box, { key: "Enter", keyCode: 229 });
    expect(fetch).not.toHaveBeenCalled();
    expect(box).toHaveValue("첫 줄\n둘째 줄");
  });

  it("중지하면 받은 부분을 남기고, 다시 생성하면 같은 질문으로 다시 요청한다", async () => {
    const first = controlledStream();
    const second = controlledStream();
    const fetch = mockStreams(first.response, second.response);
    open();
    await type("이야기 해 줘{Enter}");
    await act(async () => {
      first.token("옛날 옛적에");
    });
    expect(await screen.findByText("옛날 옛적에")).toBeInTheDocument();
    // A draft written while the answer streams stays a draft when the answer is stopped.
    const box = await type("다음 질문");
    await userEvent.click(screen.getByRole("button", { name: "답변 중지" }));
    expect(await screen.findByText("중지됨")).toBeInTheDocument();
    expect(screen.getByText("옛날 옛적에")).toBeInTheDocument();
    expect(first.cancelled).toBe(true);
    expect(box).toHaveValue("다음 질문");
    expect(fetch).toHaveBeenCalledTimes(1);
    await userEvent.clear(box);

    await userEvent.click(screen.getByRole("button", { name: "답변 다시 생성" }));
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    expect(bodyOf(fetch, 1).messages).toEqual([{ role: "user", content: "이야기 해 줘" }]);
    await act(async () => {
      second.token("새 답변");
      second.done();
    });
    expect(await screen.findByText("새 답변")).toBeInTheDocument();
    expect(screen.queryByText("옛날 옛적에")).not.toBeInTheDocument();
  });

  it("대화 지우기는 확인을 거친다", async () => {
    const stream = controlledStream();
    mockStreams(stream.response);
    open();
    await type("지울 메시지{Enter}");
    await act(async () => {
      stream.token("답");
      stream.done();
    });
    await screen.findByText("답");
    await userEvent.click(screen.getByRole("button", { name: "대화 지우기" }));
    const dialog = await screen.findByRole("dialog", { name: "대화를 지울까요?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "취소" }));
    expect(screen.getByText("지울 메시지")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "대화 지우기" }));
    await userEvent.click(
      within(await screen.findByRole("dialog", { name: "대화를 지울까요?" })).getByRole("button", {
        name: "지우기",
      }),
    );
    await waitFor(() => expect(screen.queryByText("지울 메시지")).not.toBeInTheDocument());
    expect(screen.getByRole("heading", { name: "무엇이든 물어보세요." })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("textbox", { name: "메시지" })).toHaveFocus());
  });

  it("can_chat 이 false 면 이유별 안내와 API 키로 가는 버튼을 보여 준다", async () => {
    const view = open("/console/playground", {
      ...catalog,
      can_chat: false,
      reason: "no_key",
      models: [],
      keys: [],
    });
    expect(await screen.findByRole("heading", { name: "API 키가 필요합니다." })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "API 키로 이동" })).toHaveAttribute("href", "/console/keys");
    expect(screen.getByRole("textbox", { name: "메시지" })).toBeDisabled();
    view.unmount();
    vi.restoreAllMocks();
    open("/console/playground", { ...catalog, can_chat: false, reason: "scope_missing" });
    expect(
      await screen.findByRole("heading", { name: "채팅 권한이 있는 키가 없습니다." }),
    ).toBeInTheDocument();
  });

  it("409 playground_no_key 는 대화를 남긴 채 키 안내로 바꾸고 입력을 잠근다", async () => {
    mockStreams(jsonResponse({ error: { message: "no usable key", code: "playground_no_key" } }, 409));
    open();
    await type("보내 본다{Enter}");
    expect(await screen.findByText("사용할 수 있는 API 키가 없습니다.")).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "API 키가 필요합니다." })).toBeInTheDocument();
    expect(screen.getByText("보내 본다")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "메시지" })).toBeDisabled();
  });

  it("429 는 Retry-After 를 담아 안내하고, 정책 차단은 서버 설명을 글자 그대로 보여 준다", async () => {
    const retry = controlledStream();
    const fetch = mockStreams(
      jsonResponse({ error: { message: "slow down", code: "rate_limit_exceeded" } }, 429, {
        "Retry-After": "12",
      }),
      retry.response,
      jsonResponse(
        { error: { message: "<b>DLP</b> 정책 위반으로 차단", code: "dlp_request_blocked" } },
        400,
        { "X-Request-ID": "req_blocked" },
      ),
    );
    open();
    await type("첫 질문{Enter}");
    expect(await screen.findByText("요청이 너무 많습니다.")).toBeInTheDocument();
    expect(screen.getByText(/12초 뒤에 다시 시도하세요/u)).toBeInTheDocument();
    expect(screen.getByText("첫 질문")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "다시 시도" }));
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    await act(async () => {
      retry.token("이번엔 답");
      retry.done();
    });
    expect(await screen.findByText("이번엔 답")).toBeInTheDocument();
    expect(screen.queryByText("요청이 너무 많습니다.")).not.toBeInTheDocument();

    await type("주민번호 900101-1234567{Enter}");
    expect(await screen.findByText("정책에 따라 요청이 차단되었습니다.")).toBeInTheDocument();
    // The server's text is shown as text: the markup in it is not interpreted.
    expect(screen.getByText(/<b>DLP<\/b> 정책 위반으로 차단/u)).toBeInTheDocument();
    expect(screen.getByText(/req_blocked/u)).toBeInTheDocument();
    expect(document.querySelector(".playground-failure b")).toBeNull();
  });

  it("답변 도중 연결이 끊겨도 받은 부분과 대화가 남는다", async () => {
    const stream = controlledStream();
    mockStreams(stream.response);
    open();
    await type("긴 답 부탁{Enter}");
    await act(async () => {
      stream.token("여기까지 받음");
    });
    await screen.findByText("여기까지 받음");
    await act(async () => {
      stream.fail(new TypeError("network error"));
    });
    expect(await screen.findByText("답변 도중 연결이 끊겼습니다.")).toBeInTheDocument();
    expect(screen.getByText("여기까지 받음")).toBeInTheDocument();
    expect(screen.getByText("긴 답 부탁")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "다시 시도" })).toBeInTheDocument();
  });

  it("코드 블록은 고정폭 블록과 복사 버튼으로, HTML 은 글자로 보여 준다", async () => {
    const stream = controlledStream();
    mockStreams(stream.response);
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    open();
    await type("코드{Enter}");
    await act(async () => {
      stream.token("설명 <img src=x onerror=alert(1)>\n```python\nprint('hi')\n```\n");
      stream.done();
    });
    const code = await screen.findByRole("region", { name: "코드 블록" });
    expect(code).toHaveTextContent("print('hi')");
    expect(screen.getByText(/<img src=x onerror=alert\(1\)>/u)).toBeInTheDocument();
    expect(document.querySelector(".playground-log img")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "코드 복사" }));
    expect(writeText).toHaveBeenCalledWith("print('hi')");
  });

  it("모델 목록을 못 불러오면 다시 시도할 수 있다", async () => {
    const { apiFailure } = await import("@/test/api");
    let fail = true;
    mockApi({
      "GET /me/playground/models": () => {
        if (fail) throw apiFailure("boom", 500);
        return catalog;
      },
    });
    renderConsole(<PlaygroundPage />, "my.playground", { route: "/console/playground" });
    expect(await screen.findByText("모델 목록을 불러오지 못했습니다.")).toBeInTheDocument();
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "다시 시도" }));
    expect(await screen.findByRole("combobox", { name: "모델" })).toHaveValue("public-balanced");
  });

  it("API 키로 연 세션은 모델 목록과 전송 모두에서 계정 로그인이 필요하다고 알린다", async () => {
    const { AppError } = await import("@/shared/api/error");
    mockApi({
      "GET /me/playground/models": () => {
        throw new AppError("session required", {
          kind: "permission",
          status: 403,
          code: "playground_session_required",
        });
      },
    });
    renderConsole(<PlaygroundPage />, "my.playground", { route: "/console/playground" });
    expect(await screen.findByText(/계정으로 로그인한 세션에서만 쓸 수 있습니다/u)).toBeInTheDocument();
  });

  it("전송이 403 이면 세션 필요와 IP 거절을 구분해 알린다", async () => {
    mockStreams(
      jsonResponse({ error: { message: "session required", code: "playground_session_required" } }, 403),
      jsonResponse({ error: { message: "이 위치에서는 쓸 수 없는 키입니다.", code: "ip_denied" } }, 403),
    );
    open();
    await type("하나{Enter}");
    expect(await screen.findByText("로그인한 계정으로만 쓸 수 있습니다.")).toBeInTheDocument();
    await type("둘{Enter}");
    expect(await screen.findByText("이 위치에서는 쓸 수 없는 키입니다.")).toBeInTheDocument();
  });

  it("영어로 전환하면 화면 글이 영어로 나온다", async () => {
    useEnglish();
    const stream = controlledStream();
    mockStreams(stream.response);
    open();
    expect(await screen.findByRole("heading", { name: "Playground" })).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "Ask anything." })).toBeInTheDocument();
    expect(screen.getByText("Enter to send · Shift+Enter for a new line")).toBeInTheDocument();
    await userEvent.type(screen.getByRole("textbox", { name: "Message" }), "Hello{Enter}");
    await act(async () => {
      stream.token("Hi there");
      stream.usage(3, 2);
      stream.done();
    });
    expect(await screen.findByText("Hi there")).toBeInTheDocument();
    expect(await screen.findByText("3 in · 2 out")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View in logs" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Clear conversation" })).toBeEnabled();
  });
});
