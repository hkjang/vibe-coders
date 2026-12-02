import { SupportWorkspace } from "@/features/console/feedback/SupportWorkspace";
import { PageHeader } from "@/shared/components/page/PageHeader";
import { useT } from "@/shared/i18n";

export function ContactPage(): React.JSX.Element {
  const t = useT();
  return (
    <div className="page-stack">
      <PageHeader
        showStatus={false}
        title={t("문의하기", "Contact")}
        description={t(
          "계정, 키, 비용, 오류에 대해 운영자에게 문의하고 답변을 확인합니다.",
          "Ask the operators about your account, keys, costs or errors, and read their replies.",
        )}
        status="preview"
      />
      <SupportWorkspace kind="inquiry" />
    </div>
  );
}
