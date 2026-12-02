import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderConsole, useEnglish, useKorean } from "@/features/console/docs/console-test-support";
import { apiFailure, mockApi, type ApiHandler } from "@/test/api";

import DefaultNoticeBanner, { NoticeBanner } from "./NoticeBanner";

const auth = vi.hoisted(() => ({ signedIn: true, backendVersion: "v9.9.9" }));
vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => {
      const value = testAuth({
        role: "developer",
        scopes: ["chat:completion"],
        user: { id: "usr_1" },
        backendVersion: auth.backendVersion,
      });
      return auth.signedIn ? value : { ...value, mode: "unauthenticated", user: undefined };
    },
  };
});

const notice = (id: string, changes: Record<string, unknown> = {}) => ({
  id,
  title: `공지 ${id}`,
  body: "본문",
  level: "info",
  pinned: true,
  link_url: "",
  link_label: "",
  published_at: "2026-12-01T00:00:00Z",
  ends_at: "",
  read: false,
  ...changes,
});

function open(rows: unknown[], extra: Readonly<Record<string, ApiHandler>> = {}) {
  const api = mockApi({ "GET /me/notices": () => ({ rows, unread: rows.length }), ...extra });
  // The band belongs to the shell, so it is mounted outside any one screen's feature.
  const view = renderConsole(<NoticeBanner />, "overview", { route: "/overview" });
  return { api, ...view };
}

beforeEach(() => {
  useKorean();
  auth.signedIn = true;
  auth.backendVersion = "v9.9.9";
});

describe("상단 공지 띠", () => {
  it("기본 내보내기와 이름 내보내기가 같은 컴포넌트다", () => {
    expect(DefaultNoticeBanner).toBe(NoticeBanner);
  });

  it("읽지 않은 고정 공지 가운데 가장 최근 것을 제목·등급·링크와 함께 보여 준다", async () => {
    const { api } = open([
      notice("old", { published_at: "2026-11-01T00:00:00Z" }),
      notice("new", {
        title: "오늘 밤 점검",
        level: "critical",
        published_at: "2026-12-02T00:00:00Z",
        link_url: "/app/console/notices?notice=new",
        link_label: "공지 보기",
      }),
      notice("read", { published_at: "2026-12-03T00:00:00Z", read: true }),
      notice("loose", { published_at: "2026-12-04T00:00:00Z", pinned: false }),
    ]);
    const band = await screen.findByRole("alert", { name: "고정 공지" });
    expect(band).toHaveTextContent("오늘 밤 점검");
    expect(band).toHaveTextContent("긴급");
    expect(band).toHaveAttribute("data-tone", "danger");
    expect(screen.getByRole("link", { name: "공지 보기" })).toHaveAttribute(
      "href",
      "/console/notices?notice=new",
    );
    expect(api.calls).toHaveLength(1);
    expect(api.calls[0]?.options.query).toEqual({ limit: 5 });
  });

  it("닫으면 바로 사라지고 읽음으로 표시하며, 다음 고정 공지가 이어서 보인다", async () => {
    const { api } = open(
      [
        notice("a", { published_at: "2026-12-02T00:00:00Z" }),
        notice("b", { published_at: "2026-12-01T00:00:00Z" }),
      ],
      {
        "POST /me/notices/a/read": () => ({ read: true }),
        "POST /me/notices/b/read": () => ({ read: true }),
      },
    );
    expect(await screen.findByText("공지 a")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "공지 닫기 (읽음으로 표시)" }));
    expect(screen.queryByText("공지 a")).not.toBeInTheDocument();
    expect(await screen.findByText("공지 b")).toBeInTheDocument();
    await waitFor(() => expect(api.bodies("POST /me/notices/a/read")).toHaveLength(1));
    await userEvent.click(screen.getByRole("button", { name: "공지 닫기 (읽음으로 표시)" }));
    await waitFor(() => expect(api.bodies("POST /me/notices/b/read")).toHaveLength(1));
    expect(screen.queryByRole("status", { name: "고정 공지" })).not.toBeInTheDocument();
    // Marking read updates the cached list; it does not ask the server again.
    expect(api.calls.filter((call) => call.key === "GET /me/notices")).toHaveLength(1);
  });

  it("읽음 표시가 실패해도 닫은 띠는 다시 나타나지 않는다", async () => {
    open([notice("a")], {
      "POST /me/notices/a/read": () => {
        throw apiFailure("boom", 500);
      },
    });
    await screen.findByText("공지 a");
    await userEvent.click(screen.getByRole("button", { name: "공지 닫기 (읽음으로 표시)" }));
    await waitFor(() => expect(screen.queryByText("공지 a")).not.toBeInTheDocument());
  });

  it("보여 줄 공지가 없거나, 불러오는 중이거나, 실패하면 아무것도 그리지 않는다", async () => {
    const empty = open([notice("x", { read: true })]);
    await waitFor(() => expect(empty.api.calls).toHaveLength(1));
    expect(empty.container.querySelector(".notice-band")).toBeNull();
    empty.unmount();
    vi.restoreAllMocks();

    const pending = open([], { "GET /me/notices": () => new Promise(() => undefined) });
    expect(pending.container.querySelector(".notice-band")).toBeNull();
    pending.unmount();
    vi.restoreAllMocks();

    const failed = open([], {
      "GET /me/notices": () => {
        throw apiFailure("boom", 500);
      },
    });
    await waitFor(() => expect(failed.api.calls).toHaveLength(1));
    expect(failed.container.querySelector(".notice-band")).toBeNull();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("로그인하지 않았거나 서버가 공지를 지원하지 않으면 조회하지 않는다", async () => {
    auth.signedIn = false;
    const signedOut = open([notice("a")]);
    expect(signedOut.api.calls).toHaveLength(0);
    signedOut.unmount();
    vi.restoreAllMocks();

    auth.signedIn = true;
    auth.backendVersion = "v0.86.100";
    const oldServer = open([notice("a")]);
    expect(oldServer.api.calls).toHaveLength(0);
    expect(oldServer.container.querySelector(".notice-band")).toBeNull();
  });

  it("영어로 전환하면 등급과 닫기 버튼이 영어로 나온다", async () => {
    useEnglish();
    open([notice("a", { level: "warning", link_url: "https://status.example", link_label: "" })]);
    const band = await screen.findByRole("status", { name: "Pinned notice" });
    expect(band).toHaveTextContent("Warning");
    expect(screen.getByRole("link", { name: "Learn more" })).toHaveAttribute("rel", "noopener noreferrer");
    expect(screen.getByRole("button", { name: "Dismiss notice (mark as read)" })).toBeInTheDocument();
  });
});
