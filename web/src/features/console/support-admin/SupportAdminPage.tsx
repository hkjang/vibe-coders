import { NoticesAdminTab } from "./NoticesAdminTab";
import { FeedbackAdminTab } from "./FeedbackAdminTab";
import { supportAdminMarker, supportAdminRouteId, useSupportAdminWrites } from "./use-support-admin";
import { PageHeader } from "@/shared/components/page/PageHeader";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { TabPanel, Tabs, type TabItem } from "@/shared/components/ui/Tabs";
import { useFeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { useTabParam } from "@/shared/hooks/use-tab-param";
import "@/features/access/access.css";
import "./support-admin.css";

const tabIds = ["notices", "feedback"] as const;
type TabId = (typeof tabIds)[number];

const tabs: ReadonlyArray<TabItem<TabId>> = [
  { id: "notices", label: "공지" },
  { id: "feedback", label: "피드백·문의" },
];

/** Administrator screen for the user console's notices, feedback and inquiries. */
export function SupportAdminPage(): React.JSX.Element {
  const [tab, setTab] = useTabParam<TabId>(tabIds);
  // Reads need `admin:read`; a sign-out or a role change drops what was loaded.
  const owner = useFeatureReadOwner(supportAdminRouteId, supportAdminMarker);
  const writes = useSupportAdminWrites();

  return (
    <div className="page-stack">
      <PageHeader
        title="공지·문의 관리"
        description="사용자 콘솔에 띄울 공지를 작성하고, 사용자가 보낸 피드백과 문의에 답변합니다."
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
          {writes.feedbackAccess.reason ? (
            <InlineNotice tone="warning">{writes.feedbackAccess.reason}</InlineNotice>
          ) : writes.noticeAccess.reason ? (
            <InlineNotice tone="info">{writes.noticeAccess.reason}</InlineNotice>
          ) : null}
          <Tabs
            ariaLabel="공지·문의 관리 영역"
            items={tabs}
            value={tab}
            onChange={setTab}
            panelIdPrefix="support-admin"
          />
          {tab === "notices" ? (
            <TabPanel id="notices" panelIdPrefix="support-admin" className="access-stack">
              <NoticesAdminTab owner={owner} writes={writes} />
            </TabPanel>
          ) : (
            <TabPanel id="feedback" panelIdPrefix="support-admin" className="access-stack">
              <FeedbackAdminTab owner={owner} writes={writes} />
            </TabPanel>
          )}
        </>
      )}
    </div>
  );
}
