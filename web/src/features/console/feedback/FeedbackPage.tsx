import { PageHeader } from "@/shared/components/page/PageHeader";
import { useT } from "@/shared/i18n";

import { SupportWorkspace } from "./SupportWorkspace";

export function FeedbackPage(): React.JSX.Element {
  const t = useT();
  return (
    <div className="page-stack">
      <PageHeader
        showStatus={false}
        title={t("피드백", "Feedback")}
        description={t(
          "콘솔과 모델 응답에 대한 의견을 보내고, 내가 보낸 의견을 확인합니다.",
          "Send your thoughts on the console and on model answers, and look back at what you sent.",
        )}
        status="preview"
      />
      <SupportWorkspace kind="feedback" />
    </div>
  );
}
