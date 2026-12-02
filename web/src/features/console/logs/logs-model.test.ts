import { describe, expect, it } from "vitest";

import { hasLogFilters, logFilterQuery, logStatus, logStatusLabel, parseLogFilters } from "./logs-model";

describe("log filters", () => {
  it("reads a valid filter from the URL", () => {
    const filters = parseLogFilters(
      new URLSearchParams(
        "from=2026-11-01&to=2026-11-30&model=sample-large&status=blocked&api_key_id=key_ci&q=req_",
      ),
    );
    expect(filters).toEqual({
      from: "2026-11-01",
      to: "2026-11-30",
      model: "sample-large",
      status: "blocked",
      key: "key_ci",
      q: "req_",
    });
    expect(logFilterQuery(filters)).toEqual({
      from: "2026-11-01",
      to: "2026-11-30",
      model: "sample-large",
      status: "blocked",
      key_id: "key_ci",
      q: "req_",
    });
    expect(hasLogFilters(filters)).toBe(true);
  });

  it("drops what the API would reject instead of sending it", () => {
    const filters = parseLogFilters(
      new URLSearchParams(`from=2026-13-99&to=yesterday&status=weird&q=${"x".repeat(200)}`),
    );
    expect(filters).toEqual({ from: "", to: "", model: "", status: "", key: "", q: "" });
    expect(logFilterQuery(filters)).toEqual({});
    expect(hasLogFilters(filters)).toBe(false);
  });

  it("keeps the start of a reversed range", () => {
    expect(parseLogFilters(new URLSearchParams("from=2026-11-10&to=2026-11-01"))).toMatchObject({
      from: "2026-11-10",
      to: "",
    });
  });

  it("classifies a row by its status code like the server filter", () => {
    expect(logStatus({ status_code: 200 })).toBe("ok");
    expect(logStatus({ status_code: 429 })).toBe("blocked");
    expect(logStatus({ status_code: 502 })).toBe("error");
    expect(logStatus({ status_code: 0 })).toBe("error");
    expect(logStatusLabel("blocked", (_, english) => english)).toBe("Blocked");
    expect(logStatusLabel("ok", (korean) => korean)).toBe("성공");
  });
});
