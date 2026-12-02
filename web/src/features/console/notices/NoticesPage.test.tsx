import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  currentAddress,
  renderConsole,
  useEnglish,
  useKorean,
} from "@/features/console/docs/console-test-support";
import { apiFailure, mockApi, type ApiHandler } from "@/test/api";

import { safeNoticeLink } from "./notice-model";
import { NoticesPage } from "./NoticesPage";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => testAuth({ role: "developer", scopes: ["chat:completion"], user: { id: "usr_1" } }),
  };
});

const rows = [
  {
    id: "n1",
    title: "12월 5일 정기 점검",
    body: "02:00~04:00 동안 요청이 지연될 수 있습니다.\n자세한 내용: https://not-a-link.example/plan",
    level: "warning",
    pinned: true,
    link_url: "https://status.example/maintenance",
    link_label: "점검 안내",
    published_at: "2026-12-01T00:00:00Z",
    ends_at: "2026-12-06T00:00:00Z",
    read: false,
  },
  {
    id: "n2",
    title: "새 모델 추가",
    body: "public-fast 를 쓸 수 있습니다.",
    level: "info",
    pinned: false,
    link_url: "/app/console/playground",
    link_label: "",
    published_at: "2026-11-20T00:00:00Z",
    ends_at: "",
    read: true,
  },
  {
    id: "n3",
    title: "링크가 위험한 공지",
    body: "본문",
    level: "critical",
    pinned: false,
    link_url: "javascript:alert(1)",
    link_label: "눌러 보세요",
    published_at: "2026-11-10T00:00:00Z",
    ends_at: "",
    read: true,
  },
];

function open(route = "/console/notices", extra: Readonly<Record<string, ApiHandler>> = {}) {
  const api = mockApi({
    "GET /me/notices": () => ({ rows, unread: 1 }),
    "POST /me/notices/n1/read": () => ({ read: true }),
    ...extra,
  });
  renderConsole(<NoticesPage />, "my.notices", { route });
  return api;
}

beforeEach(() => {
  useKorean();
});

describe("공지 화면", () => {
  it("등급 배지, 고정 표시, 날짜, 읽지 않음 점과 함께 목록을 보여 준다", async () => {
    const api = open();
    const list = within(await screen.findByRole("navigation", { name: "공지 목록" }));
    const first = list.getByRole("button", { name: /12월 5일 정기 점검/u });
    expect(within(first).getByText("주의")).toBeInTheDocument();
    expect(within(first).getByText("고정")).toBeInTheDocument();
    expect(within(first).getByRole("img", { name: "읽지 않음" })).toBeInTheDocument();
    expect(within(first).getByText("2026년 12월 1일")).toBeInTheDocument();
    const second = list.getByRole("button", { name: /새 모델 추가/u });
    expect(within(second).queryByRole("img", { name: "읽지 않음" })).not.toBeInTheDocument();
    expect(screen.getByText("읽지 않음 1")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "공지를 선택하세요." })).toBeInTheDocument();
    expect(api.calls[0]?.options.query).toEqual({ limit: 100 });
    expect(api.bodies("POST /me/notices/n1/read")).toHaveLength(0);
  });

  it("공지를 고르면 주소에 남고, 본문을 글자 그대로 보여 주며 읽음으로 표시한다", async () => {
    const api = open();
    await userEvent.click(await screen.findByRole("button", { name: /12월 5일 정기 점검/u }));
    expect(currentAddress()).toBe("/console/notices?notice=n1");
    const detail = within(screen.getByRole("region", { name: "공지 내용" }));
    expect(detail.getByRole("heading", { name: "12월 5일 정기 점검" })).toBeInTheDocument();
    // The address inside the body stays text; the notice's own link is the only link.
    expect(detail.getByText(/https:\/\/not-a-link\.example\/plan/u)).toBeInTheDocument();
    const links = detail.getAllByRole("link");
    expect(links).toHaveLength(1);
    expect(links[0]).toHaveAttribute("href", "https://status.example/maintenance");
    expect(links[0]).toHaveAttribute("rel", "noopener noreferrer");
    expect(links[0]).toHaveAttribute("target", "_blank");
    expect(links[0]).toHaveTextContent("점검 안내");
    await waitFor(() => expect(api.bodies("POST /me/notices/n1/read")).toHaveLength(1));
    await waitFor(() => expect(screen.queryByText("읽지 않음 1")).not.toBeInTheDocument());
    expect(screen.queryByRole("img", { name: "읽지 않음" })).not.toBeInTheDocument();
    // Read once; the cache update must not trigger a second mark.
    expect(api.bodies("POST /me/notices/n1/read")).toHaveLength(1);
  });

  it("주소가 가리키는 공지를 바로 열고, 콘솔 안 링크는 화면 이동으로 연다", async () => {
    const api = open("/console/notices?notice=n2");
    const detail = within(await screen.findByRole("region", { name: "공지 내용" }));
    expect(await detail.findByRole("heading", { name: "새 모델 추가" })).toBeInTheDocument();
    const link = detail.getByRole("link", { name: "자세히 보기" });
    expect(link).toHaveAttribute("href", "/console/playground");
    expect(link).not.toHaveAttribute("target");
    // Already read: nothing to mark.
    expect(api.calls.filter((call) => call.key.startsWith("POST"))).toHaveLength(0);
    // The back button is for narrow screens, where the detail replaces the list.
    fireEvent.click(detail.getByText("목록으로"));
    expect(currentAddress()).toBe("/console/notices");
  });

  it("http(s) 와 /app 경로가 아닌 링크는 만들지 않는다", async () => {
    open("/console/notices?notice=n3");
    const detail = within(await screen.findByRole("region", { name: "공지 내용" }));
    expect(await detail.findByRole("heading", { name: "링크가 위험한 공지" })).toBeInTheDocument();
    expect(detail.queryByRole("link")).not.toBeInTheDocument();
    expect(detail.queryByText("눌러 보세요")).not.toBeInTheDocument();

    expect(safeNoticeLink("https://a.example/x")).toEqual({ kind: "external", href: "https://a.example/x" });
    expect(safeNoticeLink("/app/console/docs?x=1")).toEqual({ kind: "internal", to: "/console/docs?x=1" });
    for (const unsafe of [
      "javascript:alert(1)",
      "//evil.example",
      "/admin",
      "/app//evil.example",
      "data:text/html,x",
      "https://user:pw@a.example",
      "ftp://a.example",
      "https://a.example/ x",
      "",
    ])
      expect(safeNoticeLink(unsafe)).toBeUndefined();
  });

  it("없는 공지를 가리키는 주소는 안내하고 목록으로 돌아가게 한다", async () => {
    open("/console/notices?notice=gone");
    expect(await screen.findByRole("heading", { name: "공지를 찾을 수 없습니다." })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "목록으로" }));
    expect(currentAddress()).toBe("/console/notices");
  });

  it("공지가 없을 때와 불러오지 못했을 때를 구분한다", async () => {
    let mode: "empty" | "error" | "ok" = "error";
    open("/console/notices", {
      "GET /me/notices": () => {
        if (mode === "error") throw apiFailure("boom", 500, "req_notice");
        return mode === "empty" ? { rows: [], unread: 0 } : { rows, unread: 1 };
      },
    });
    expect(await screen.findByText("공지를 불러오지 못했습니다.")).toBeInTheDocument();
    expect(screen.getByText(/req_notice/u)).toBeInTheDocument();
    mode = "empty";
    await userEvent.click(screen.getByRole("button", { name: "다시 시도" }));
    expect(await screen.findByRole("heading", { name: "공지가 없습니다." })).toBeInTheDocument();
    expect(screen.queryByText("공지를 불러오지 못했습니다.")).not.toBeInTheDocument();
  });

  it("영어로 전환하면 화면 글과 날짜가 영어로 나온다", async () => {
    useEnglish();
    open("/console/notices?notice=n2");
    expect(await screen.findByRole("heading", { level: 1, name: "Notices" })).toBeInTheDocument();
    expect(await screen.findByText("1 unread")).toBeInTheDocument();
    const list = within(screen.getByRole("navigation", { name: "Notice list" }));
    expect(list.getByText("Warning")).toBeInTheDocument();
    expect(list.getByText("Pinned")).toBeInTheDocument();
    expect(list.getByText("Dec 1, 2026")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Learn more" })).toBeInTheDocument();
    expect(screen.getByText("Back to the list")).toBeInTheDocument();
  });
});
