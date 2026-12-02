import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  currentAddress,
  renderConsole,
  useEnglish,
  useKorean,
} from "@/features/console/docs/console-test-support";
import { toast } from "@/shared/notifications/toast";
import { usePreferences } from "@/shared/stores/preferences";
import { apiFailure, mockApi, type ApiHandler } from "@/test/api";

import { FeedbackPage } from "./FeedbackPage";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => testAuth({ role: "developer", scopes: ["chat:completion"], user: { id: "usr_1" } }),
  };
});
vi.mock("@/shared/notifications/toast", () => ({
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() },
}));

const stored = (changes: Record<string, unknown> = {}) => ({
  id: "fb_1",
  kind: "feedback",
  category: "feature",
  subject: "",
  message: "모델 비교 화면이 있으면 좋겠습니다.",
  rating: 4,
  page: "/app/console/usage",
  status: "answered",
  reply: "다음 버전에 넣겠습니다.",
  replied_at: "2026-12-02T03:00:00Z",
  created_at: "2026-12-01T03:00:00Z",
  ...changes,
});

function open(
  route = "/console/feedback",
  extra: Readonly<Record<string, ApiHandler>> = {},
  readOnly = false,
) {
  const api = mockApi({
    "GET /me/feedback": () => ({ rows: [stored()], count: 1 }),
    "POST /me/feedback": (options) =>
      stored({ id: "fb_2", ...(options.body as object), status: "open", reply: "" }),
    ...extra,
  });
  renderConsole(<FeedbackPage />, "my.feedback", { route, readOnly });
  return api;
}

beforeEach(() => {
  useKorean();
  vi.mocked(toast.error).mockClear();
  vi.mocked(toast.success).mockClear();
  usePreferences.setState({ recentFeatures: ["my.feedback", "my.usage", "my.dashboard"] });
});

describe("피드백 화면", () => {
  it("분류·만족도·내용과 직전 화면 경로를 담아 보내고 내역으로 옮겨 간다", async () => {
    const api = open();
    await userEvent.selectOptions(screen.getByRole("combobox", { name: /분류/u }), "feature");
    await userEvent.click(screen.getByRole("radio", { name: "4점" }));
    await userEvent.type(screen.getByRole("textbox", { name: /내용/u }), "  모델 비교가 필요해요  ");
    expect(screen.getByText("11 / 4,000")).toBeInTheDocument();
    expect(screen.getByText("/app/console/usage")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "의견 보내기" }));
    await waitFor(() => expect(api.bodies("POST /me/feedback")).toHaveLength(1));
    expect(api.bodies("POST /me/feedback")[0]).toEqual({
      kind: "feedback",
      category: "feature",
      message: "모델 비교가 필요해요",
      rating: 4,
      page: "/app/console/usage",
    });
    expect(await screen.findByRole("tab", { name: "내역", selected: true })).toBeInTheDocument();
    expect(currentAddress()).toBe("/console/feedback?tab=history");
    expect(toast.success).toHaveBeenCalledWith("의견을 보냈습니다. 고맙습니다.");
    // The form is empty again for the next one.
    await userEvent.click(screen.getByRole("tab", { name: "작성" }));
    expect(screen.getByRole("textbox", { name: /내용/u })).toHaveValue("");
  });

  it("만족도와 화면 경로는 빼고 보낼 수 있다", async () => {
    const api = open();
    await userEvent.click(screen.getByRole("radio", { name: "2점" }));
    await userEvent.click(screen.getByRole("button", { name: "지우기" }));
    await userEvent.click(screen.getByRole("checkbox", { name: /직전에 보던 화면을 함께 보내기/u }));
    await userEvent.type(screen.getByRole("textbox", { name: /내용/u }), "좋아요");
    await userEvent.click(screen.getByRole("button", { name: "의견 보내기" }));
    await waitFor(() => expect(api.bodies("POST /me/feedback")).toHaveLength(1));
    expect(api.bodies("POST /me/feedback")[0]).toEqual({
      kind: "feedback",
      category: "ui",
      message: "좋아요",
    });
  });

  it("내용이 비었거나 4,000자를 넘으면 보내지 않는다", async () => {
    const api = open();
    await userEvent.click(screen.getByRole("button", { name: "의견 보내기" }));
    expect(await screen.findByText("내용을 입력하세요.")).toBeInTheDocument();
    const box = screen.getByRole("textbox", { name: /내용/u });
    expect(box).toHaveFocus();
    await userEvent.click(box);
    await userEvent.paste("가".repeat(4001));
    expect(screen.getByText("4,000자까지 쓸 수 있습니다.")).toBeInTheDocument();
    expect(screen.getByText("4,001 / 4,000")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "의견 보내기" }));
    expect(api.bodies("POST /me/feedback")).toHaveLength(0);
  });

  it("API 키처럼 보이는 값이 있으면 경고하고 보내기를 막는다", async () => {
    const api = open();
    expect(screen.getByText("API 키, 비밀번호, 개인정보를 붙여 넣지 마세요.")).toBeInTheDocument();
    const box = screen.getByRole("textbox", { name: /내용/u });
    await userEvent.click(box);
    await userEvent.paste("이 키가 안 됩니다 vc_sk_abcdefghijklmnopqrstuvwxyz0123456789");
    expect(await screen.findByText(/API 키나 토큰처럼 보이는 값이 있습니다/u)).toBeInTheDocument();
    const send = screen.getByRole("button", { name: "의견 보내기" });
    expect(send).toBeDisabled();
    await userEvent.clear(box);
    await userEvent.paste("이 키가 안 됩니다 (이름: 노트북)");
    expect(screen.queryByText(/API 키나 토큰처럼 보이는 값이 있습니다/u)).not.toBeInTheDocument();
    expect(send).toBeEnabled();
    expect(api.bodies("POST /me/feedback")).toHaveLength(0);
  });

  it("429 면 잠시 후 다시 보내라고 알리고 작성한 내용을 그대로 둔다", async () => {
    const api = open("/console/feedback", {
      "POST /me/feedback": () => {
        throw apiFailure("too many", 429);
      },
    });
    await userEvent.type(screen.getByRole("textbox", { name: /내용/u }), "한 번 더 보냅니다");
    await userEvent.click(screen.getByRole("button", { name: "의견 보내기" }));
    await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1));
    expect(vi.mocked(toast.error).mock.calls[0]?.[0]).toMatch(/잠시 후 다시 보내 주세요/u);
    expect(screen.getByRole("textbox", { name: /내용/u })).toHaveValue("한 번 더 보냅니다");
    expect(screen.getByRole("tab", { name: "작성", selected: true })).toBeInTheDocument();
    expect(api.bodies("POST /me/feedback")).toHaveLength(1);
  });

  it("내역 탭은 주소로 열리고 상태·만족도·답변과 답변 시각을 보여 준다", async () => {
    const api = open("/console/feedback?tab=history");
    const list = within(await screen.findByRole("list", { name: "내 의견" }));
    expect(list.getByText("답변 완료")).toBeInTheDocument();
    expect(list.getByText("기능 제안")).toBeInTheDocument();
    expect(list.getByText("4/5")).toBeInTheDocument();
    expect(list.getByText("모델 비교 화면이 있으면 좋겠습니다.")).toBeInTheDocument();
    expect(list.getByText("운영자 답변")).toBeInTheDocument();
    expect(list.getByText("다음 버전에 넣겠습니다.")).toBeInTheDocument();
    expect(list.getByText("12월 2일 12:00:00")).toBeInTheDocument();
    expect(api.calls[0]?.options.query).toEqual({ kind: "feedback", limit: 10, offset: 0 });
  });

  it("작성 중에 내역을 보고 와도 내용이 남고, 내역이 비면 작성으로 안내한다", async () => {
    open("/console/feedback", { "GET /me/feedback": () => ({ rows: [], count: 0 }) });
    await userEvent.type(screen.getByRole("textbox", { name: /내용/u }), "쓰던 글");
    await userEvent.click(screen.getByRole("tab", { name: "내역" }));
    expect(await screen.findByRole("heading", { name: "보낸 의견이 없습니다." })).toBeInTheDocument();
    expect(screen.getByText("작성 중인 내용이 작성 탭에 그대로 있습니다.")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "이어서 쓰기" }));
    expect(screen.getByRole("textbox", { name: /내용/u })).toHaveValue("쓰던 글");
    expect(currentAddress()).toBe("/console/feedback");
  });

  it("내역은 서버 페이지로 넘기고 주소에 남긴다", async () => {
    const api = open("/console/feedback?tab=history", {
      "GET /me/feedback": (options) => {
        const offset = (options.query as { offset: number }).offset;
        return {
          rows: [stored({ id: `fb_${String(offset)}`, message: `의견 ${String(offset)}` })],
          count: 23,
        };
      },
    });
    expect(await screen.findByText("의견 0")).toBeInTheDocument();
    expect(screen.getByText("1 / 3 페이지")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "다음" }));
    expect(await screen.findByText("의견 10")).toBeInTheDocument();
    expect(currentAddress()).toBe("/console/feedback?tab=history&page=2");
    expect(api.calls.at(-1)?.options.query).toEqual({ kind: "feedback", limit: 10, offset: 10 });
  });

  it("내역을 못 불러오면 다시 시도할 수 있다", async () => {
    let fail = true;
    open("/console/feedback?tab=history", {
      "GET /me/feedback": () => {
        if (fail) throw apiFailure("boom", 500, "req_history");
        return { rows: [stored()], count: 1 };
      },
    });
    expect(await screen.findByText("내역을 불러오지 못했습니다.")).toBeInTheDocument();
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "다시 시도" }));
    expect(await screen.findByText("다음 버전에 넣겠습니다.")).toBeInTheDocument();
  });

  it("읽기 전용 화면에서는 보낼 수 없다", async () => {
    const api = open("/console/feedback", {}, true);
    expect(screen.getByText("이 화면은 지금 읽기 전용이라 보낼 수 없습니다.")).toBeInTheDocument();
    await userEvent.type(screen.getByRole("textbox", { name: /내용/u }), "보내 보기");
    expect(screen.getByRole("button", { name: "의견 보내기" })).toBeDisabled();
    expect(api.bodies("POST /me/feedback")).toHaveLength(0);
  });

  it("영어로 전환하면 화면 글이 영어로 나온다", async () => {
    useEnglish();
    open();
    expect(screen.getByRole("heading", { level: 1, name: "Feedback" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Write" })).toBeInTheDocument();
    expect(screen.getByText("Do not paste API keys, passwords or personal data.")).toBeInTheDocument();
    expect(screen.getByRole("option", { name: "Feature request" })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "5 of 5" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("tab", { name: "History" }));
    const list = within(await screen.findByRole("list", { name: "My feedback" }));
    expect(list.getByText("Answered")).toBeInTheDocument();
    expect(list.getByText("Reply from the operators")).toBeInTheDocument();
    expect(screen.getByText("1 item sent")).toBeInTheDocument();
  });
});
