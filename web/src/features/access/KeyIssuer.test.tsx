import { fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  issuedByAccount,
  issuerFields,
  keyIssueRoute,
  keyIssuerName,
  ownerIssuerText,
} from "@/features/access/key-issuer";
import { ApiKeysTab } from "@/features/access/users/ApiKeysTab";
import { apiKeyPublicSchema } from "@/shared/api/domains/access.schemas";
import { FeatureAccessContext } from "@/shared/feature-access/context";
import { mockApi } from "@/test/api";
import { renderScreen } from "@/test/render";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return { useAuth: () => testAuth() };
});
afterEach(() => vi.restoreAllMocks());

const created_at = "2026-12-01T03:04:05Z";
const adminIssued = apiKeyPublicSchema.parse({
  id: "key_admin",
  name: "관리자가 만든 키",
  status: "active",
  created_at,
  created_by: "usr_root",
  created_by_label: "홍길동 (root@example.com)",
  created_via: "admin_console",
});
const selfIssued = apiKeyPublicSchema.parse({
  id: "key_self",
  name: "직접 만든 키",
  status: "active",
  created_at,
  created_by: "usr_dev",
  created_by_label: "김개발 (dev@example.com)",
  created_via: "self_service",
});
const rotatedKey = apiKeyPublicSchema.parse({
  id: "key_rot",
  name: "교체된 새 키",
  status: "active",
  created_at,
  created_by: "usr_dev",
  created_by_label: "김개발 (dev@example.com)",
  created_via: "rotation",
  rotated_from: "key_self",
});
const envKey = apiKeyPublicSchema.parse({
  id: "key_env",
  name: "설정 키",
  status: "active",
  created_at,
  created_by: "environment",
  created_by_label: "환경 변수(PROXY_API_KEYS)",
  created_via: "environment",
});
// A server older than v0.86.188 sends no issuer fields at all.
const oldServerKey = apiKeyPublicSchema.parse({
  id: "key_old",
  name: "예전 키",
  status: "active",
  created_at,
});

describe("발급자 모델", () => {
  it("이전 서버의 키는 기록 없음으로 읽는다", () => {
    expect(oldServerKey.created_via).toBe("");
    expect(keyIssueRoute(oldServerKey)).toBe("unknown");
    expect(keyIssuerName(oldServerKey)).toBe("기록 없음");
    expect(ownerIssuerText(oldServerKey)).toBe("기록 없음");
    expect(keyIssueRoute({ created_via: "made_up" })).toBe("unknown");
  });

  it("키 주인에게 직접 발급과 관리자 발급을 구분해 보여 준다", () => {
    expect(ownerIssuerText(selfIssued)).toBe("직접 발급");
    expect(ownerIssuerText(rotatedKey)).toBe("직접 교체");
    expect(ownerIssuerText(adminIssued)).toBe("관리자 홍길동 (root@example.com)");
    expect(ownerIssuerText({ ...adminIssued, created_by: "", created_by_label: "" })).toBe(
      "관리자 (발급 계정 기록 없음)",
    );
    expect(ownerIssuerText(envKey)).toBe("환경 변수(PROXY_API_KEYS)");
  });

  it("/me/keys 처럼 발급자 계정 ID 없이 이름만 와도 관리자 발급을 보여 준다", () => {
    const meView = { ...adminIssued, created_by: "" };
    expect(ownerIssuerText(meView)).toBe("관리자 홍길동 (root@example.com)");
    expect(ownerIssuerText({ ...meView, created_by_label: "관리자 (발급 계정 기록 없음)" })).toBe(
      "관리자 (발급 계정 기록 없음)",
    );
    expect(
      ownerIssuerText({
        created_at: "",
        created_by: "",
        created_by_label: "관리자 토큰",
        created_via: "api",
      }),
    ).toBe("관리자 토큰");
  });

  it("고정 표식은 계정으로 연결하지 않는다", () => {
    expect(issuedByAccount(adminIssued)).toBe(true);
    expect(issuedByAccount(envKey)).toBe(false);
    expect(issuedByAccount({ created_by: "admin_token:abc", created_via: "service_account" })).toBe(false);
    expect(issuedByAccount({ created_by: "anonymous", created_via: "api" })).toBe(false);
    expect(issuerFields({ created_via: 3, created_by: "usr_x" })).toEqual({
      created_at: "",
      created_by: "usr_x",
      created_by_label: "",
      created_via: "",
    });
  });
});

function openKeys(route = "/access/users?tab=keys") {
  mockApi({
    "GET /admin/api-keys": (options) => {
      const id = (options.query as { id?: string } | undefined)?.id;
      const rows = [adminIssued, selfIssued, rotatedKey, envKey, oldServerKey];
      return { api_keys: id ? rows.filter((row) => row.id === id) : rows, revoke_review_supported: true };
    },
  });
  renderScreen(
    <FeatureAccessContext.Provider value={{ featureId: "access.users", permitted: true, readOnly: false }}>
      <ApiKeysTab canWrite={false} isSuperAdmin={false} writeDeniedReason="조회 전용" />
    </FeatureAccessContext.Provider>,
    { route },
  );
}

describe("관리자 키 목록의 발급자", () => {
  it("발급자 열에 이름·계정 링크·발급 경로 배지와 발급 시각 툴팁을 보여 준다", async () => {
    openKeys();
    expect(await screen.findByRole("columnheader", { name: "발급자" })).toBeVisible();
    const adminRow = screen.getByRole("row", { name: /관리자가 만든 키/ });
    const link = within(adminRow).getByRole("link", {
      name: "발급자 홍길동 (root@example.com) 계정 상세 보기",
    });
    expect(link).toHaveAttribute("href", "/access/users/accounts?account_id=usr_root");
    expect(within(adminRow).getByText("관리자 콘솔")).toBeVisible();
    expect(link.closest("[title]")).toHaveAttribute("title", expect.stringContaining(created_at));

    const envRow = screen.getByRole("row", { name: /설정 키/ });
    expect(within(envRow).queryByRole("link", { name: /발급자/ })).not.toBeInTheDocument();
    expect(within(envRow).getByText("환경 변수(PROXY_API_KEYS)")).toBeVisible();

    const oldRow = screen.getByRole("row", { name: /예전 키/ });
    expect(within(oldRow).getAllByText("기록 없음").length).toBeGreaterThan(0);
  });

  it("발급 경로와 발급자 검색으로 거른다", async () => {
    openKeys();
    await screen.findByRole("row", { name: /관리자가 만든 키/ });
    fireEvent.change(screen.getByLabelText("발급 경로"), { target: { value: "self_service" } });
    expect(screen.getByRole("row", { name: /직접 만든 키/ })).toBeVisible();
    expect(screen.queryByRole("row", { name: /관리자가 만든 키/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("row", { name: /교체된 새 키/ })).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("발급 경로"), { target: { value: "all" } });
    fireEvent.change(screen.getByLabelText("검색"), { target: { value: "홍길동" } });
    expect(screen.getByRole("row", { name: /관리자가 만든 키/ })).toBeVisible();
    expect(screen.queryByRole("row", { name: /직접 만든 키/ })).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("검색"), { target: { value: "" } });
    fireEvent.change(screen.getByLabelText("발급 경로"), { target: { value: "unknown" } });
    expect(screen.getByRole("row", { name: /예전 키/ })).toBeVisible();
    expect(screen.queryByRole("row", { name: /설정 키/ })).not.toBeInTheDocument();
  });

  it("교체된 키 상세에 발급자와 교체 전 키 링크를 보여 준다", async () => {
    openKeys("/access/users?tab=keys&api_key_id=key_rot");
    const panel = within(await screen.findByRole("dialog", { name: "API 키 상세" }));
    expect(await panel.findByText("교체 전 키")).toBeVisible();
    expect(panel.getByRole("link", { name: "key_self" })).toHaveAttribute(
      "href",
      expect.stringContaining("api_key_id=key_self"),
    );
    expect(panel.getByText("교체")).toBeVisible();
    expect(panel.getByRole("link", { name: /발급자 김개발/ })).toBeVisible();
  });
});
