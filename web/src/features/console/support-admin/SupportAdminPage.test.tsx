import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { currentAddress, renderConsole } from "@/features/console/docs/console-test-support";
import { AppError } from "@/shared/api/error";
import { apiFailure, mockApi, type ApiHandler } from "@/test/api";

import { noticeState } from "./notice-form";
import { formatSeoul, fromSeoulInput, toSeoulInput } from "./seoul-time";
import { SupportAdminPage } from "./SupportAdminPage";
import { teamAdminNoticeReason } from "./use-support-admin";

const auth = vi.hoisted(() => ({ role: "admin", scopes: ["admin:read", "admin:write"] }));
vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return { useAuth: () => testAuth({ role: auth.role, scopes: auth.scopes }) };
});
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() }));
vi.mock("@/shared/notifications/toast", () => ({ toast }));

const notice = (changes: Record<string, unknown> = {}) => ({
  id: "n1",
  title: "정기 점검",
  body: "02:00~04:00 점검합니다.",
  level: "warning",
  pinned: true,
  link_url: "",
  link_label: "",
  starts_at: "2026-12-01T00:00:00Z",
  ends_at: "",
  audience_roles: ["developer"],
  enabled: true,
  created_at: "2026-11-30T00:00:00Z",
  updated_at: "2026-11-30T00:00:00Z",
  created_by: "admin@example.com",
  ...changes,
});

const item = (changes: Record<string, unknown> = {}) => ({
  id: "iq_1",
  kind: "inquiry",
  category: "key",
  subject: "키가 401 을 받습니다",
  message: "어제부터 [REDACTED] 키로 401 이 납니다.",
  rating: 0,
  page: "/app/console/keys",
  status: "open",
  reply: "",
  replied_at: "",
  created_at: "2026-12-01T03:00:00Z",
  user_id: "usr_9",
  user_email: "dev@example.com",
  replied_by: "",
  ...changes,
});

const summary = {
  total: 7,
  rows: [
    { kind: "inquiry", status: "open", count: 2 },
    { kind: "inquiry", status: "answered", count: 1 },
    { kind: "feedback", status: "open", count: 3 },
    { kind: "feedback", status: "in_progress", count: 1 },
  ],
};

function open(route = "/system/support", extra: Readonly<Record<string, ApiHandler>> = {}, readOnly = false) {
  const api = mockApi({
    "GET /admin/notices": () => ({ rows: [notice()], count: 1 }),
    "GET /admin/feedback": () => ({
      rows: [
        item(),
        item({
          id: "fb_1",
          kind: "feedback",
          subject: "",
          category: "ui",
          message: "화면이 좋아요",
          user_email: "user2@example.com",
          status: "answered",
          reply: "감사합니다",
          rating: 5,
        }),
      ],
      count: 2,
    }),
    "GET /admin/feedback/summary": () => summary,
    ...extra,
  });
  renderConsole(<SupportAdminPage />, "system.support", { route, readOnly });
  return api;
}

beforeEach(() => {
  auth.role = "admin";
  auth.scopes = ["admin:read", "admin:write"];
});

describe("공지·문의 관리", () => {
  it("공지 목록에 등급·상태·게시 기간(한국 시간)·대상을 보여 준다", async () => {
    open();
    const table = within(await screen.findByRole("table", { name: "공지 목록" }));
    const row = within(table.getByRole("rowheader", { name: /정기 점검/u }).closest("tr") as HTMLElement);
    expect(row.getByText("주의")).toBeInTheDocument();
    expect(row.getByText("게시 중")).toBeInTheDocument();
    expect(row.getByText(/2026\. 12\. 01\. 09:00 ~ 계속/u)).toBeInTheDocument();
    expect(row.getByText("개발자")).toBeInTheDocument();
    expect(row.getByText("상단 고정")).toBeInTheDocument();
  });

  it("공지를 작성하면 한국 시간 게시 기간과 대상 역할을 담아 등록하고, 띠 미리보기를 보여 준다", async () => {
    const api = open("/system/support", {
      "POST /admin/notices": (options) => notice({ id: "n2", ...(options.body as object) }),
    });
    await userEvent.click(await screen.findByRole("button", { name: "공지 작성" }));
    const dialog = within(await screen.findByRole("dialog", { name: "공지 작성" }));
    await userEvent.type(dialog.getByRole("textbox", { name: /제목/u }), "새 모델 추가");
    await userEvent.type(dialog.getByRole("textbox", { name: /내용/u }), "public-fast 를 쓸 수 있습니다.");
    await userEvent.selectOptions(dialog.getByRole("combobox", { name: "등급" }), "success");
    await userEvent.click(dialog.getByRole("switch", { name: "상단 고정 (띠로 표시)" }));
    await userEvent.type(dialog.getByRole("textbox", { name: "링크 주소" }), "/app/console/playground");
    await userEvent.type(dialog.getByRole("textbox", { name: "링크 이름" }), "써 보기");
    await userEvent.type(dialog.getByLabelText("게시 시작 (한국 시간)"), "2026-12-05T09:00");
    await userEvent.type(dialog.getByLabelText("게시 종료 (한국 시간)"), "2026-12-12T18:30");
    await userEvent.click(dialog.getByRole("checkbox", { name: /개발자/u }));
    await userEvent.click(dialog.getByRole("checkbox", { name: /팀 운영자/u }));

    const preview = within(dialog.getByRole("group", { name: "띠 미리보기" }));
    expect(preview.getByText("새 모델 추가")).toBeInTheDocument();
    expect(preview.getByText("완료")).toBeInTheDocument();
    expect(preview.getByText("써 보기")).toBeInTheDocument();
    // The preview does not navigate.
    expect(preview.queryByRole("link")).not.toBeInTheDocument();

    await userEvent.click(dialog.getByRole("button", { name: "공지 등록" }));
    await waitFor(() => expect(api.bodies("POST /admin/notices")).toHaveLength(1));
    expect(api.bodies("POST /admin/notices")[0]).toEqual({
      title: "새 모델 추가",
      body: "public-fast 를 쓸 수 있습니다.",
      level: "success",
      pinned: true,
      link_url: "/app/console/playground",
      link_label: "써 보기",
      starts_at: "2026-12-05T09:00:00+09:00",
      ends_at: "2026-12-12T18:30:00+09:00",
      audience_roles: ["developer", "team_manager"],
      enabled: true,
    });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "공지 작성" })).not.toBeInTheDocument());
  });

  it("공지 입력을 검증한다: 제목·내용 필수, 링크 형식, 종료는 시작 뒤", async () => {
    const api = open();
    await userEvent.click(await screen.findByRole("button", { name: "공지 작성" }));
    const dialog = within(await screen.findByRole("dialog", { name: "공지 작성" }));
    await userEvent.type(dialog.getByRole("textbox", { name: "링크 주소" }), "javascript:alert(1)");
    await userEvent.type(dialog.getByLabelText("게시 시작 (한국 시간)"), "2026-12-05T09:00");
    await userEvent.type(dialog.getByLabelText("게시 종료 (한국 시간)"), "2026-12-05T08:00");
    await userEvent.click(dialog.getByRole("button", { name: "공지 등록" }));
    expect(await dialog.findByText("제목을 입력하세요.")).toBeInTheDocument();
    expect(dialog.getByText("내용을 입력하세요.")).toBeInTheDocument();
    expect(dialog.getByText("https://, http:// 또는 /app/ 로 시작해야 합니다.")).toBeInTheDocument();
    expect(dialog.getByText("종료는 시작보다 뒤여야 합니다.")).toBeInTheDocument();
    expect(api.bodies("POST /admin/notices")).toHaveLength(0);
  });

  it("공지를 수정하면 저장된 값으로 시작하고 PUT 으로 보낸다", async () => {
    const api = open("/system/support", {
      "PUT /admin/notices/n1": (options) => notice(options.body as Record<string, unknown>),
    });
    await userEvent.click(await screen.findByRole("button", { name: "정기 점검 수정" }));
    const dialog = within(await screen.findByRole("dialog", { name: "공지 수정" }));
    expect(dialog.getByRole("textbox", { name: /제목/u })).toHaveValue("정기 점검");
    expect(dialog.getByLabelText("게시 시작 (한국 시간)")).toHaveValue("2026-12-01T09:00");
    expect(dialog.getByRole("checkbox", { name: /개발자/u })).toBeChecked();
    await userEvent.click(dialog.getByRole("switch", { name: "게시 사용" }));
    await userEvent.click(dialog.getByRole("checkbox", { name: /개발자/u }));
    await userEvent.click(dialog.getByRole("button", { name: "수정 저장" }));
    await waitFor(() => expect(api.bodies("PUT /admin/notices/n1")).toHaveLength(1));
    expect(api.bodies("PUT /admin/notices/n1")[0]).toMatchObject({
      title: "정기 점검",
      enabled: false,
      audience_roles: [],
      starts_at: "2026-12-01T09:00:00+09:00",
      ends_at: "",
    });
  });

  it("공지 삭제는 확인을 거친다", async () => {
    const api = open("/system/support", { "DELETE /admin/notices/n1": () => ({ status: "deleted" }) });
    await userEvent.click(await screen.findByRole("button", { name: "정기 점검 삭제" }));
    const dialog = within(await screen.findByRole("dialog", { name: "공지를 삭제할까요?" }));
    expect(api.calls.filter((call) => call.key.startsWith("DELETE"))).toHaveLength(0);
    await userEvent.click(dialog.getByRole("button", { name: "삭제" }));
    await waitFor(() =>
      expect(api.calls.filter((call) => call.key === "DELETE /admin/notices/n1")).toHaveLength(1),
    );
  });

  it("피드백·문의 탭은 요약 건수와 서버 필터·검색·페이지를 주소와 맞춘다", async () => {
    const api = open("/system/support?tab=feedback&kind=inquiry&status=open&q=401&page=2");
    expect(await screen.findByRole("table", { name: "피드백·문의 목록" })).toBeInTheDocument();
    const list = (): unknown =>
      api.calls.filter((call) => call.key === "GET /admin/feedback").at(-1)?.options.query;
    expect(list()).toEqual({ kind: "inquiry", status: "open", q: "401", limit: 20, offset: 20 });
    expect(screen.getByRole("combobox", { name: "종류" })).toHaveValue("inquiry");
    expect(screen.getByRole("combobox", { name: "상태" })).toHaveValue("open");
    expect(screen.getByRole("searchbox", { name: "검색" })).toHaveValue("401");

    const stats = within(screen.getByRole("region", { name: "피드백·문의 요약" }));
    expect(stats.getByText("7")).toBeInTheDocument();
    expect(stats.getByText("피드백 4 · 문의 3")).toBeInTheDocument();
    expect(stats.getByText("2")).toBeInTheDocument();

    await userEvent.selectOptions(screen.getByRole("combobox", { name: "상태" }), "answered");
    await waitFor(() =>
      expect(list()).toEqual({ kind: "inquiry", status: "answered", q: "401", limit: 20, offset: 0 }),
    );
    expect(currentAddress()).toBe("/system/support?tab=feedback&kind=inquiry&status=answered&q=401");

    const search = screen.getByRole("searchbox", { name: "검색" });
    await userEvent.clear(search);
    await userEvent.type(search, "dev@example.com{Enter}");
    await waitFor(() =>
      expect(list()).toEqual({
        kind: "inquiry",
        status: "answered",
        q: "dev@example.com",
        limit: 20,
        offset: 0,
      }),
    );
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "종류" }), "");
    await waitFor(() =>
      expect(list()).toEqual({ status: "answered", q: "dev@example.com", limit: 20, offset: 0 }),
    );
  });

  it("인증정보처럼 보이는 검색어는 주소에 넣지 않는다", async () => {
    const api = open("/system/support?tab=feedback");
    const search = await screen.findByRole("searchbox", { name: "검색" });
    await userEvent.click(search);
    await userEvent.paste("vc_sk_abcdefghijklmnopqrstuvwxyz0123456789");
    await userEvent.click(screen.getByRole("button", { name: "검색" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("인증정보로 보이는 검색어");
    expect(currentAddress()).toBe("/system/support?tab=feedback");
    expect(api.calls.filter((call) => call.key === "GET /admin/feedback")).toHaveLength(1);
  });

  it("항목을 열면 가려진 내용과 작성자 이메일을 보여 주고, 답변을 쓰면 상태와 함께 PATCH 한다", async () => {
    const api = open("/system/support?tab=feedback", {
      "PATCH /admin/feedback/iq_1": (options) => item({ ...(options.body as object) }),
    });
    await userEvent.click(await screen.findByRole("button", { name: /키가 401 을 받습니다 열기/u }));
    expect(currentAddress()).toBe("/system/support?tab=feedback&item=iq_1");
    const sheet = within(await screen.findByRole("dialog", { name: "키가 401 을 받습니다" }));
    expect(sheet.getByText("dev@example.com")).toBeInTheDocument();
    expect(sheet.getByText("어제부터 [REDACTED] 키로 401 이 납니다.")).toBeInTheDocument();
    expect(sheet.getByText("/app/console/keys")).toBeInTheDocument();
    const save = sheet.getByRole("button", { name: "답변·상태 저장" });
    expect(save).toBeDisabled();
    expect(sheet.getByRole("combobox", { name: "상태" })).toHaveValue("open");

    await userEvent.type(
      sheet.getByRole("textbox", { name: "답변" }),
      "키가 만료되었습니다. 새 키를 발급해 주세요.",
    );
    // Replying to a waiting inquiry proposes "answered"; the administrator may overrule.
    expect(sheet.getByRole("combobox", { name: "상태" })).toHaveValue("answered");
    await userEvent.click(save);
    await waitFor(() => expect(api.bodies("PATCH /admin/feedback/iq_1")).toHaveLength(1));
    expect(api.bodies("PATCH /admin/feedback/iq_1")[0]).toEqual({
      status: "answered",
      reply: "키가 만료되었습니다. 새 키를 발급해 주세요.",
    });
    await waitFor(() => expect(currentAddress()).toBe("/system/support?tab=feedback"));
  });

  it("상태만 바꾸면 상태만 보내고, 실패하면 초안을 남긴 채 열려 있다", async () => {
    let fail = true;
    const api = open("/system/support?tab=feedback&item=iq_1", {
      "PATCH /admin/feedback/iq_1": (options) => {
        if (fail) throw apiFailure("boom", 500);
        return item({ ...(options.body as object) });
      },
    });
    const sheet = within(await screen.findByRole("dialog", { name: "키가 401 을 받습니다" }));
    await userEvent.selectOptions(sheet.getByRole("combobox", { name: "상태" }), "in_progress");
    await userEvent.click(sheet.getByRole("button", { name: "답변·상태 저장" }));
    await waitFor(() => expect(api.bodies("PATCH /admin/feedback/iq_1")).toHaveLength(1));
    expect(api.bodies("PATCH /admin/feedback/iq_1")[0]).toEqual({ status: "in_progress" });
    expect(sheet.getByRole("combobox", { name: "상태" })).toHaveValue("in_progress");
    expect(currentAddress()).toBe("/system/support?tab=feedback&item=iq_1");
    fail = false;
    await userEvent.click(sheet.getByRole("button", { name: "답변·상태 저장" }));
    await waitFor(() => expect(currentAddress()).toBe("/system/support?tab=feedback"));
  });

  it("admin:write 가 없으면 읽기만 할 수 있다", async () => {
    auth.scopes = ["admin:read"];
    const api = open("/system/support?tab=feedback&item=iq_1");
    expect(
      await screen.findAllByText("공지와 답변을 변경하려면 admin:write 권한이 필요합니다."),
    ).not.toHaveLength(0);
    const sheet = within(await screen.findByRole("dialog", { name: "키가 401 을 받습니다" }));
    expect(sheet.getByRole("textbox", { name: "답변" })).toBeDisabled();
    expect(sheet.getByRole("button", { name: "답변·상태 저장" })).toBeDisabled();
    await userEvent.click(sheet.getByRole("button", { name: "닫기" }));
    await userEvent.click(screen.getByRole("tab", { name: "공지" }));
    expect(await screen.findByRole("button", { name: "공지 작성" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "정기 점검 삭제" })).toBeDisabled();
    expect(api.calls.filter((call) => !call.key.startsWith("GET"))).toHaveLength(0);
  });

  it("팀 관리자는 공지를 바꿀 수 없지만 자기 팀 피드백에는 admin:write 없이 답변한다", async () => {
    auth.role = "team_admin";
    auth.scopes = ["admin:read"];
    const api = open("/system/support?tab=feedback&item=iq_1", {
      "PATCH /admin/feedback/iq_1": () => {
        throw new AppError("not found", { kind: "http", status: 404, code: "feedback_not_found" });
      },
    });
    const sheet = within(await screen.findByRole("dialog", { name: "키가 401 을 받습니다" }));
    await userEvent.type(sheet.getByRole("textbox", { name: "답변" }), "확인해 보겠습니다.");
    await userEvent.click(sheet.getByRole("button", { name: "답변·상태 저장" }));
    await waitFor(() => expect(api.bodies("PATCH /admin/feedback/iq_1")).toHaveLength(1));
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        "이 항목을 찾지 못했습니다. 삭제되었거나 내 팀의 피드백·문의가 아닙니다.",
        expect.anything(),
      ),
    );
    // The draft stays for another try.
    expect(sheet.getByRole("textbox", { name: "답변" })).toHaveValue("확인해 보겠습니다.");
  });

  it("팀 관리자에게는 공지 작성·삭제가 잠기고 그 이유를 보여 준다", async () => {
    auth.role = "team_admin";
    auth.scopes = ["admin:read", "admin:write"];
    open();
    expect(await screen.findByRole("button", { name: "공지 작성" })).toBeDisabled();
    expect(await screen.findByRole("button", { name: "정기 점검 삭제" })).toBeDisabled();
    expect(screen.getByText(teamAdminNoticeReason)).toBeInTheDocument();
  });

  it("서버가 notice_scope_denied 로 거절하면 그 이유를 알린다", async () => {
    open("/system/support", {
      "DELETE /admin/notices/n1": () => {
        throw new AppError("denied", { kind: "permission", status: 403, code: "notice_scope_denied" });
      },
    });
    await userEvent.click(await screen.findByRole("button", { name: "정기 점검 삭제" }));
    const dialog = within(await screen.findByRole("dialog"));
    await userEvent.click(dialog.getByRole("button", { name: /^삭제$/u }));
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(teamAdminNoticeReason, expect.anything()));
  });

  it("admin:read 가 없으면 아무것도 조회하지 않는다", async () => {
    auth.scopes = ["chat:completion"];
    const api = open();
    expect(await screen.findByText("조회 권한을 확인하세요.")).toBeInTheDocument();
    expect(api.calls).toHaveLength(0);
  });

  it("목록이 비었을 때와 불러오지 못했을 때를 구분한다", async () => {
    open("/system/support", {
      "GET /admin/notices": () => ({ rows: [], count: 0 }),
      "GET /admin/feedback": () => {
        throw apiFailure("boom", 500, "req_admin");
      },
    });
    expect(await screen.findByRole("heading", { name: "등록한 공지가 없습니다." })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("tab", { name: "피드백·문의" }));
    expect(await screen.findByText(/피드백·문의 목록/u, { selector: "strong" })).toBeInTheDocument();
    expect(screen.getByText(/req_admin/u)).toBeInTheDocument();
  });
});

describe("한국 시간 입력", () => {
  it("RFC 3339 와 datetime-local 값을 서울 기준으로 오간다", () => {
    expect(toSeoulInput("2026-12-01T00:00:00Z")).toBe("2026-12-01T09:00");
    expect(toSeoulInput("2026-12-31T23:30:00+09:00")).toBe("2026-12-31T23:30");
    expect(toSeoulInput("")).toBe("");
    expect(toSeoulInput("nonsense")).toBe("");
    expect(fromSeoulInput("2026-12-05T09:00")).toBe("2026-12-05T09:00:00+09:00");
    expect(Date.parse(fromSeoulInput("2026-12-05T09:00"))).toBe(Date.parse("2026-12-05T00:00:00Z"));
    expect(fromSeoulInput("")).toBe("");
    expect(fromSeoulInput("2026-13-45T99:00")).toBe("");
    expect(formatSeoul("2026-12-01T00:00:00Z")).toBe("2026. 12. 01. 09:00");
  });

  it("게시 상태를 꺼짐·예약·종료·게시 중으로 나눈다", () => {
    const now = Date.parse("2026-12-02T00:00:00Z");
    const base = { ...notice(), id: "x" } as Parameters<typeof noticeState>[0];
    expect(noticeState({ ...base, enabled: false }, now)).toBe("off");
    expect(noticeState({ ...base, starts_at: "2026-12-03T00:00:00Z" }, now)).toBe("scheduled");
    expect(noticeState({ ...base, ends_at: "2026-12-01T12:00:00Z" }, now)).toBe("ended");
    expect(noticeState({ ...base, starts_at: "", ends_at: "" }, now)).toBe("live");
  });
});
