import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { apiFailure, mockApi, type ApiHandler } from "@/test/api";

import { renderConsole, useEnglish, useKorean } from "./console-test-support";
import { docExamples } from "./doc-examples";
import { DocsPage } from "./DocsPage";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => testAuth({ role: "developer", scopes: ["chat:completion"], user: { id: "usr_1" } }),
  };
});

function open(extra: Readonly<Record<string, ApiHandler>> = {}) {
  const api = mockApi({
    "GET /me/onboarding-pack": (options) => ({
      client: (options.query as { client: string }).client,
      base_url: "https://gateway.example/v1",
      mcp_url: "https://gateway.example/mcp/gateway",
      available_models: ["public-balanced"],
      recommended_models: [],
      scopes: [],
    }),
    ...extra,
  });
  renderConsole(<DocsPage />, "my.docs", { route: "/console/docs" });
  return api;
}

beforeEach(() => {
  useKorean();
});

describe("문서 화면", () => {
  it("이 게이트웨이의 주소로 curl·Python·Node 예제를 만들고 복사할 수 있다", async () => {
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    open();
    expect(screen.getByRole("heading", { level: 1, name: "문서" })).toBeInTheDocument();
    expect(await screen.findByText("https://gateway.example/v1")).toBeInTheDocument();
    const curl = screen.getByRole("region", { name: "curl 예제" });
    expect(curl).toHaveTextContent("curl https://gateway.example/v1/chat/completions");
    expect(curl).toHaveTextContent('"model": "public-balanced"');

    await userEvent.click(screen.getByRole("tab", { name: "Python" }));
    const python = screen.getByRole("region", { name: "Python 예제" });
    expect(python).toHaveTextContent('base_url="https://gateway.example/v1"');
    expect(python).toHaveTextContent("from openai import OpenAI");
    await userEvent.click(screen.getByRole("button", { name: "Python 예제 복사" }));
    expect(writeText).toHaveBeenCalledWith(
      docExamples("https://gateway.example/v1", "public-balanced", "안녕하세요!").python,
    );
    expect(await screen.findByText("복사됨")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("tab", { name: "Node.js" }));
    expect(screen.getByRole("region", { name: "Node.js 예제" })).toHaveTextContent(
      'baseURL: "https://gateway.example/v1"',
    );
    expect(screen.getByRole("region", { name: "모델 목록 예제" })).toHaveTextContent(
      "curl https://gateway.example/v1/models",
    );
  });

  it("알아 둘 헤더와 오류 코드 표를 보여 준다", async () => {
    open();
    const headers = within(await screen.findByRole("table", { name: "응답 헤더" }));
    expect(headers.getByRole("rowheader", { name: "X-Request-ID" })).toBeInTheDocument();
    expect(headers.getByRole("rowheader", { name: "x-ratelimit-remaining-requests" })).toBeInTheDocument();
    const errors = within(screen.getByRole("table", { name: "오류 코드" }));
    expect(errors.getByRole("rowheader", { name: "invalid_api_key" })).toBeInTheDocument();
    expect(errors.getByRole("rowheader", { name: "rate_limit_exceeded" })).toBeInTheDocument();
    expect(
      errors.getByRole("rowheader", { name: "token_limit_exceeded · krw_limit_exceeded" }),
    ).toBeInTheDocument();
    expect(errors.getByRole("rowheader", { name: "model_denied" })).toBeInTheDocument();
    expect(errors.getAllByText("429")).toHaveLength(2);
  });

  it("API 문서와 OpenAPI 는 같은 주소의 새 탭으로, 사용자 가이드는 외부 사이트로 표시한다", async () => {
    open();
    const swagger = await screen.findByRole("link", { name: /API 문서 \(Swagger\)/u });
    expect(swagger).toHaveAttribute("href", "/swagger");
    expect(swagger).toHaveAttribute("target", "_blank");
    expect(swagger).toHaveAttribute("rel", "noopener noreferrer");
    expect(screen.getByRole("link", { name: /OpenAPI JSON/u })).toHaveAttribute("href", "/openapi.json");
    const guide = screen.getByRole("link", { name: /사용자 가이드/u });
    expect(guide).toHaveAttribute("href", "https://hkjang.github.io/vibe-coders/");
    expect(guide).toHaveAttribute("rel", "noopener noreferrer");
    expect(screen.getByText("외부 사이트")).toBeInTheDocument();
    expect(screen.getByText(/폐쇄망에서는 열리지 않을 수 있습니다/u)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "API 키 화면 열기" })).toHaveAttribute("href", "/console/keys");
  });

  it("주소를 확인하지 못하면 알리고, 다시 시도하면 서버 주소로 바뀐다", async () => {
    let fail = true;
    const pack = {
      client: "openai-sdk",
      base_url: "https://gateway.example/v1",
      mcp_url: "https://gateway.example/mcp/gateway",
      available_models: [],
      recommended_models: [],
      scopes: [],
    };
    open({
      "GET /me/onboarding-pack": () => {
        if (fail) throw apiFailure("boom", 500);
        return pack;
      },
    });
    expect(await screen.findByText("게이트웨이 주소를 확인하지 못했습니다.")).toBeInTheDocument();
    expect(screen.getByText("미확인")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "curl 예제" })).toHaveTextContent(
      `curl ${window.location.origin}/v1/chat/completions`,
    );
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "다시 시도" }));
    expect(await screen.findByText("https://gateway.example/v1")).toBeInTheDocument();
    // No model was advertised: the examples fall back to the automatic router.
    expect(screen.getByRole("region", { name: "curl 예제" })).toHaveTextContent('"model": "vibe/auto"');
  });

  it("예제에 넣는 값은 문자열 밖으로 빠져나오지 못한다", () => {
    const examples = docExamples("https://gateway.example/v1", 'a"b', "it's");
    expect(examples.python).toContain('model="a\\"b"');
    expect(examples.curl).toContain("it'\\''s");
  });

  it("영어로 전환하면 화면 글이 영어로 나온다", async () => {
    useEnglish();
    open();
    expect(screen.getByRole("heading", { level: 1, name: "Docs" })).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "Quick start" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "curl example" })).toHaveTextContent('"content": "Hello!"');
    expect(screen.getByRole("table", { name: "Error codes" })).toBeInTheDocument();
    expect(screen.getByText("External site")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /User guide/u })).toBeInTheDocument();
  });
});
