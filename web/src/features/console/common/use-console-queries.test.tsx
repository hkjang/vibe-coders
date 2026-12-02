import { screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { ConsolePage } from "@/features/console/common/ConsolePage";
import { usageFixture } from "@/features/console/common/fixtures";
import { renderConsole, setLanguage } from "@/features/console/common/test-utils";
import { useConsoleUsageQuery } from "@/features/console/common/use-console-queries";
import { FeatureAccessContext } from "@/shared/feature-access/context";
import { mockApi } from "@/test/api";
import { renderScreen } from "@/test/render";

const runtime = vi.hoisted(() => ({ id: "usr_1", signedIn: true }));
vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => {
      const auth = testAuth({ role: "developer", scopes: ["chat:completion"], user: { id: runtime.id } });
      return runtime.signedIn ? auth : { ...auth, user: undefined };
    },
  };
});

function Probe({ days }: { days: number }) {
  const usage = useConsoleUsageQuery({ days, model: "", key_id: undefined });
  return <p>{usage.data ? `requests ${usage.data.totals.requests}` : "loading"}</p>;
}

describe("console queries", () => {
  beforeEach(() => {
    runtime.id = "usr_1";
    runtime.signedIn = true;
    setLanguage("ko");
  });

  it("reads without an admin scope, keyed by the user and the screen", async () => {
    const api = mockApi({ "GET /me/usage": () => usageFixture });
    const { client } = renderConsole(
      <ConsolePage featureId="my.usage" title="t">
        <Probe days={7} />
      </ConsolePage>,
      "my.usage",
    );
    expect(await screen.findByText("requests 47912")).toBeVisible();
    // Empty filters are not sent.
    expect(api.calls[0]?.options.query).toEqual({ days: 7 });
    const key = client.getQueryCache().getAll()[0]?.queryKey ?? [];
    expect(key.slice(0, 3)).toEqual(["console", "usage", { days: 7 }]);
    expect(key).toContain("usr_1");
    expect(key).toContain("console-read");
  });

  it("fills missing fields from the schema so a sparse response still renders", async () => {
    mockApi({ "GET /me/usage": () => ({ totals: { requests: 3 } }) });
    renderConsole(
      <ConsolePage featureId="my.usage" title="t">
        <Probe days={30} />
      </ConsolePage>,
      "my.usage",
    );
    expect(await screen.findByText("requests 3")).toBeVisible();
  });

  it("does not read for another screen's access context or without a user", async () => {
    const api = mockApi({ "GET /me/usage": () => usageFixture });
    const wrong = renderScreen(
      <FeatureAccessContext.Provider value={{ featureId: "my.cost", readOnly: false, permitted: true }}>
        <ConsolePage featureId="my.usage" title="t">
          <Probe days={30} />
        </ConsolePage>
      </FeatureAccessContext.Provider>,
    );
    expect(await screen.findByRole("alert")).toHaveTextContent("내 데이터를 볼 수 없습니다.");
    wrong.unmount();
    runtime.signedIn = false;
    renderConsole(
      <ConsolePage featureId="my.usage" title="t">
        <Probe days={30} />
      </ConsolePage>,
      "my.usage",
    );
    expect(await screen.findByRole("alert")).toHaveTextContent("내 데이터를 볼 수 없습니다.");
    await waitFor(() => expect(api.calls).toHaveLength(0));
  });
});
