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

import { ContactPage } from "./ContactPage";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => testAuth({ role: "developer", scopes: ["chat:completion"], user: { id: "usr_1" } }),
  };
});
vi.mock("@/shared/notifications/toast", () => ({
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() },
}));

const inquiry = (changes: Record<string, unknown> = {}) => ({
  id: "iq_1",
  kind: "inquiry",
  category: "key",
  subject: "키가 401 을 받습니다",
  message: "어제부터 노트북 키로 401 이 납니다.",
  rating: 0,
  page: "",
  status: "open",
  reply: "",
  replied_at: "",
  created_at: "2026-12-01T03:00:00Z",
  ...changes,
});

function open(route = "/console/contact", extra: Readonly<Record<string, ApiHandler>> = {}) {
  const api = mockApi({
    "GET /me/feedback": () => ({ rows: [inquiry()], count: 1 }),
    "POST /me/feedback": (options) => inquiry({ id: "iq_2", ...(options.body as object) }),
    ...extra,
  });
  renderConsole(<ContactPage />, "my.contact", { route });
  return api;
}

beforeEach(() => {
  useKorean();
  vi.mocked(toast.error).mockClear();
  vi.mocked(toast.success).mockClear();
  usePreferences.setState({ recentFeatures: ["my.contact", "my.keys"] });
});

describe("문의하기 화면", () => {
  it("분류·제목·내용을 문의로 보내고 내역에서 진행 상태를 본다", async () => {
    const api = open();
    expect(screen.queryByRole("radio")).not.toBeInTheDocument();
    await userEvent.selectOptions(screen.getByRole("combobox", { name: /분류/u }), "error");
    await userEvent.type(screen.getByRole("textbox", { name: /제목/u }), "요청이 502 로 끝납니다");
    await userEvent.type(screen.getByRole("textbox", { name: /내용/u }), "요청 ID req_abc 가 502 였습니다.");
    await userEvent.click(screen.getByRole("button", { name: "문의 보내기" }));
    await waitFor(() => expect(api.bodies("POST /me/feedback")).toHaveLength(1));
    expect(api.bodies("POST /me/feedback")[0]).toEqual({
      kind: "inquiry",
      category: "error",
      subject: "요청이 502 로 끝납니다",
      message: "요청 ID req_abc 가 502 였습니다.",
      page: "/app/console/keys",
    });
    expect(toast.success).toHaveBeenCalledWith("문의를 접수했습니다.");
    expect(currentAddress()).toBe("/console/contact?tab=history");
    const list = within(await screen.findByRole("list", { name: "내 문의" }));
    expect(list.getByRole("heading", { name: "키가 401 을 받습니다" })).toBeInTheDocument();
    expect(list.getByText("접수")).toBeInTheDocument();
    expect(list.getByText("API 키")).toBeInTheDocument();
    expect(api.calls.at(-1)?.options.query).toEqual({ kind: "inquiry", limit: 10, offset: 0 });
  });

  it("제목과 내용이 있어야 보낸다", async () => {
    const api = open();
    await userEvent.click(screen.getByRole("button", { name: "문의 보내기" }));
    expect(await screen.findByText("제목을 입력하세요.")).toBeInTheDocument();
    expect(screen.getByText("내용을 입력하세요.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /제목/u })).toHaveFocus();
    expect(screen.getByRole("textbox", { name: /제목/u })).toHaveAttribute("maxlength", "160");
    expect(api.bodies("POST /me/feedback")).toHaveLength(0);
  });

  it("제목이나 내용에 키·토큰처럼 보이는 값이 있으면 보내기를 막는다", async () => {
    const api = open();
    await userEvent.type(screen.getByRole("textbox", { name: /내용/u }), "헤더는 이렇게 보냈습니다");
    const subject = screen.getByRole("textbox", { name: /제목/u });
    await userEvent.click(subject);
    await userEvent.paste("Authorization: Bearer sk-proj-abcdefghijklmnop");
    expect(await screen.findByText(/API 키나 토큰처럼 보이는 값이 있습니다/u)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "문의 보내기" })).toBeDisabled();
    expect(api.bodies("POST /me/feedback")).toHaveLength(0);
  });

  it("실패하면 이유를 알리고 작성한 내용을 그대로 둔다", async () => {
    open("/console/contact", {
      "POST /me/feedback": () => {
        throw apiFailure("boom", 500);
      },
    });
    await userEvent.type(screen.getByRole("textbox", { name: /제목/u }), "제목");
    await userEvent.type(screen.getByRole("textbox", { name: /내용/u }), "내용");
    await userEvent.click(screen.getByRole("button", { name: "문의 보내기" }));
    await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1));
    expect(vi.mocked(toast.error).mock.calls[0]?.[0]).toMatch(/작성한 내용은 그대로 있습니다/u);
    expect(screen.getByRole("textbox", { name: /제목/u })).toHaveValue("제목");
    expect(screen.getByRole("textbox", { name: /내용/u })).toHaveValue("내용");
  });

  it("답변이 달린 문의는 답변과 답변 시각을 보여 준다", async () => {
    open("/console/contact?tab=history", {
      "GET /me/feedback": () => ({
        rows: [
          inquiry({
            status: "answered",
            reply: "키가 만료되었습니다.\n새 키를 발급해 주세요.",
            replied_at: "2026-12-02T00:30:00Z",
          }),
        ],
        count: 1,
      }),
    });
    const list = within(await screen.findByRole("list", { name: "내 문의" }));
    expect(list.getByText("답변 완료")).toBeInTheDocument();
    expect(list.getByText(/키가 만료되었습니다\./u)).toBeInTheDocument();
    expect(list.getByText("12월 2일 09:30:00")).toBeInTheDocument();
  });

  it("영어로 전환하면 화면 글이 영어로 나온다", async () => {
    useEnglish();
    open();
    expect(screen.getByRole("heading", { level: 1, name: "Contact" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /Subject/u })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: "Cost and limits" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Send inquiry" }));
    expect(await screen.findByText("Please write a subject.")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("tab", { name: "History" }));
    expect(await screen.findByText("1 inquiry")).toBeInTheDocument();
    expect(screen.getByText("Received")).toBeInTheDocument();
  });
});
