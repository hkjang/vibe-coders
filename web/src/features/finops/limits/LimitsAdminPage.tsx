import { PageHeader } from "@/shared/components/page/PageHeader";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { TabPanel, Tabs, type TabItem } from "@/shared/components/ui/Tabs";
import { useFeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { useSearchState } from "@/shared/hooks/use-search-state";
import { useTabParam } from "@/shared/hooks/use-tab-param";

import { LimitDefaultsTab } from "./LimitDefaultsTab";
import { LimitLiveTab } from "./LimitLiveTab";
import { LimitTargetsTab } from "./LimitTargetsTab";
import { limitsMarker, limitsRouteId, useLimitWrites } from "./use-limits-admin";
import "@/features/access/access.css";
import "./limits-admin.css";

const tabIds = ["users", "keys", "live", "defaults"] as const;
type TabId = (typeof tabIds)[number];

const tabs: ReadonlyArray<TabItem<TabId>> = [
  { id: "users", label: "사용자" },
  { id: "keys", label: "API 키" },
  { id: "live", label: "실시간 사용량" },
  { id: "defaults", label: "기본값" },
];

/** Spend limits and rate limits of every user and API key (docs/ADMIN_GUIDE.md "한도 관리"). */
export function LimitsAdminPage(): React.JSX.Element {
  const [tab] = useTabParam<TabId>(tabIds);
  const [, update] = useSearchState();
  // Paging, sorting, the open item and the owner filter belong to one tab.
  const setTab = (id: TabId): void =>
    update({
      tab: id === "users" ? undefined : id,
      page: undefined,
      sort: undefined,
      item: undefined,
      user: undefined,
    });
  const owner = useFeatureReadOwner(limitsRouteId, limitsMarker);
  const writes = useLimitWrites();

  return (
    <div className="page-stack limits-page">
      <PageHeader
        title="한도 관리"
        description="사용자별·키별 지출 한도(일간·월간 금액과 토큰), 키의 요청당 상한, 분당 속도 제한을 한곳에서 보고 바꿉니다. 지금 누가 많이 쓰는지 실시간으로 보고 키를 바로 일시정지할 수도 있습니다."
        status="preview"
      />
      {!owner.readable || owner.denied ? (
        <InlineNotice
          tone="warning"
          title="조회 권한을 확인하세요."
          actions={
            owner.readable ? (
              <Button size="small" onClick={owner.restart}>
                다시 조회
              </Button>
            ) : undefined
          }
        >
          이 화면을 보려면 admin:read 권한이 필요합니다. 권한이 거부되어 불러온 내용을 지웠습니다.
        </InlineNotice>
      ) : (
        <>
          {writes.targetAccess.reason ? (
            <InlineNotice tone="warning">
              {writes.targetAccess.reason} 지금은 읽기만 할 수 있습니다.
            </InlineNotice>
          ) : writes.teamAdmin ? (
            <InlineNotice tone="info">팀 관리자는 내 팀의 사용자와 키만 보고 바꿀 수 있습니다.</InlineNotice>
          ) : null}
          <Tabs
            ariaLabel="한도 관리 영역"
            items={tabs}
            value={tab}
            onChange={setTab}
            panelIdPrefix="limits"
          />
          {tab === "live" ? (
            <TabPanel id="live" panelIdPrefix="limits" className="access-stack">
              <LimitLiveTab owner={owner} writes={writes} />
            </TabPanel>
          ) : tab === "defaults" ? (
            <TabPanel id="defaults" panelIdPrefix="limits" className="access-stack">
              <LimitDefaultsTab owner={owner} writes={writes} />
            </TabPanel>
          ) : (
            <TabPanel id={tab} panelIdPrefix="limits" className="access-stack">
              <LimitTargetsTab
                key={tab}
                scope={tab === "users" ? "user" : "api_key"}
                owner={owner}
                writes={writes}
              />
            </TabPanel>
          )}
        </>
      )}
    </div>
  );
}
