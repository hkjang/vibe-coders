import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { accountPageRowSchema } from "@/shared/api/domains/account-page.schemas";
import { TeamSourceBadge } from "./team-source";

describe("TeamSourceBadge", () => {
  it("팀 출처를 한국어 배지로 보여 준다", () => {
    const { rerender, container } = render(<TeamSourceBadge source="sso_department" />);
    expect(screen.getByText("부서 속성(SSO)")).toBeInTheDocument();
    rerender(<TeamSourceBadge source="sso_groups" />);
    expect(screen.getByText("그룹(SSO)")).toBeInTheDocument();
    rerender(<TeamSourceBadge source="manual" />);
    expect(screen.getByText("관리자 지정")).toBeInTheDocument();
    rerender(<TeamSourceBadge source="" />);
    expect(container).toBeEmptyDOMElement();
  });

  it("모르는 값이나 없는 값은 배지 없이 받아들인다", () => {
    const row = {
      id: "usr_1",
      email: "a@example.invalid",
      name: "",
      role: "developer",
      status: "active",
      team_id: "t",
      team_name: "T",
      created_at: "2026-12-01T00:00:00Z",
    };
    expect(accountPageRowSchema.parse(row).team_source).toBe("");
    expect(accountPageRowSchema.parse({ ...row, team_source: "future" }).team_source).toBe("");
    expect(accountPageRowSchema.parse({ ...row, team_source: "sso_department" }).team_source).toBe(
      "sso_department",
    );
  });
});
