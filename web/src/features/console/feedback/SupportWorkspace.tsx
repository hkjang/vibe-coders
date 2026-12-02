import { Send, Star } from "lucide-react";
import { useCallback, useId, useRef, useState } from "react";

import { useAuth } from "@/app/auth/AuthProvider";
import {
  feedbackCategories,
  supportLimits,
  type FeedbackCreate,
  type FeedbackKind,
} from "@/shared/api/domains/console-support";
import { FormField } from "@/shared/components/form/FormField";
import { Button } from "@/shared/components/ui/Button";
import { Checkbox } from "@/shared/components/ui/Checkbox";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { Input } from "@/shared/components/ui/Input";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { Select } from "@/shared/components/ui/Select";
import { TabPanel, Tabs, type TabItem } from "@/shared/components/ui/Tabs";
import { Textarea } from "@/shared/components/ui/Textarea";
import { useTabParam } from "@/shared/hooks/use-tab-param";
import { useLocaleFormat, useT } from "@/shared/i18n";
import { containsPotentialSecret } from "@/shared/security/secrets";
import { usePreferences } from "@/shared/stores/preferences";
import { useDraftGuard } from "@/shared/unsaved/use-draft-guard";
import { cn } from "@/shared/utils/cn";

import { SupportHistory } from "./SupportHistory";
import { defaultCategory, feedbackCategoryLabel, previousScreenPath } from "./support-model";
import { useSubmitFeedback } from "./use-support";
import "./support.css";

const tabIds = ["write", "history"] as const;
type TabId = (typeof tabIds)[number];

interface Draft {
  category: string;
  subject: string;
  message: string;
  rating: number;
  includePage: boolean;
}

const emptyDraft = (kind: FeedbackKind): Draft => ({
  category: defaultCategory[kind],
  subject: "",
  message: "",
  rating: 0,
  includePage: true,
});

/**
 * The two tabs both the feedback page and the inquiry page are made of: write, and
 * what I sent. The draft lives here, above the tabs, so looking at the history and
 * coming back does not lose it.
 */
export function SupportWorkspace({ kind }: { kind: FeedbackKind }): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  const auth = useAuth();
  const [tab, setTab] = useTabParam<TabId>(tabIds);
  const [draft, setDraft] = useState<Draft>(() => emptyDraft(kind));
  const [attempted, setAttempted] = useState(false);
  // The previous screen is fixed when the form opens; it must not follow later visits.
  const [page] = useState(() => previousScreenPath(usePreferences.getState().recentFeatures, kind));
  const messageRef = useRef<HTMLTextAreaElement>(null);
  const subjectRef = useRef<HTMLInputElement>(null);
  const ratingName = useId();
  const isInquiry = kind === "inquiry";

  const reset = useCallback((): void => {
    setDraft(emptyDraft(kind));
    setAttempted(false);
  }, [kind]);
  const { access, mutation } = useSubmitFeedback(kind, () => {
    reset();
    setTab("history");
  });

  const dirty = draft.subject.trim() !== "" || draft.message.trim() !== "" || draft.rating !== 0;
  useDraftGuard({
    dirty,
    externalPending: mutation.isPending,
    keepMounted: true,
    // The tab is a query parameter; switching it keeps the draft above.
    keepsDraftOnSamePage: true,
    onDiscard: reset,
  });

  const message = draft.message.trim();
  const subject = draft.subject.trim();
  // Checked while typing: the sooner someone learns a key is in the text, the better.
  const secretLike = containsPotentialSecret(`${subject}\n${message}`, auth.credentialPrefixes);
  const messageError =
    message.length > supportLimits.feedbackMessage
      ? t(
          `${format.number(supportLimits.feedbackMessage)}자까지 쓸 수 있습니다.`,
          `Use at most ${format.number(supportLimits.feedbackMessage)} characters.`,
        )
      : attempted && message === ""
        ? t("내용을 입력하세요.", "Please write a message.")
        : undefined;
  const subjectError = !isInquiry
    ? undefined
    : subject.length > supportLimits.feedbackSubject
      ? t(
          `${format.number(supportLimits.feedbackSubject)}자까지 쓸 수 있습니다.`,
          `Use at most ${format.number(supportLimits.feedbackSubject)} characters.`,
        )
      : attempted && subject === ""
        ? t("제목을 입력하세요.", "Please write a subject.")
        : undefined;

  const submit = (): void => {
    if (mutation.isPending) return;
    setAttempted(true);
    if (!access.allowed || secretLike) return;
    if (isInquiry && (subject === "" || subject.length > supportLimits.feedbackSubject)) {
      subjectRef.current?.focus();
      return;
    }
    if (message === "" || message.length > supportLimits.feedbackMessage) {
      messageRef.current?.focus();
      return;
    }
    const body: FeedbackCreate = {
      kind,
      category: draft.category as FeedbackCreate["category"],
      message,
      ...(isInquiry ? { subject } : {}),
      ...(!isInquiry && draft.rating > 0 ? { rating: draft.rating } : {}),
      ...(draft.includePage && page ? { page } : {}),
    };
    mutation.mutate(body);
  };

  const tabs: ReadonlyArray<TabItem<TabId>> = [
    { id: "write", label: t("작성", "Write") },
    { id: "history", label: t("내역", "History") },
  ];
  const prefix = `support-${kind}`;

  return (
    <>
      <Tabs
        ariaLabel={isInquiry ? t("문의 영역", "Inquiry sections") : t("피드백 영역", "Feedback sections")}
        items={tabs}
        value={tab}
        onChange={setTab}
        panelIdPrefix={prefix}
      />
      {tab === "write" ? (
        <TabPanel id="write" panelIdPrefix={prefix}>
          <SectionCard
            title={isInquiry ? t("문의 작성", "New inquiry") : t("의견 보내기", "Send feedback")}
            description={
              isInquiry
                ? t(
                    "운영자가 확인하고 답변합니다. 답변은 내역 탭에서 볼 수 있습니다.",
                    "An operator will read it and reply. You will find the reply under History.",
                  )
                : t(
                    "좋았던 점, 불편한 점, 바라는 점을 알려 주세요. 제품을 고치는 데 씁니다.",
                    "Tell us what works, what gets in your way and what you wish for. We use it to improve the product.",
                  )
            }
          >
            <form
              className="support-form"
              noValidate
              aria-label={isInquiry ? t("문의 작성", "New inquiry") : t("의견 보내기", "Send feedback")}
              onSubmit={(event) => {
                event.preventDefault();
                submit();
              }}
            >
              <InlineNotice
                tone="warning"
                title={t(
                  "API 키, 비밀번호, 개인정보를 붙여 넣지 마세요.",
                  "Do not paste API keys, passwords or personal data.",
                )}
              >
                {t(
                  "서버가 저장 전에 민감한 값을 가리지만, 처음부터 넣지 않는 것이 안전합니다. 키를 알려야 하면 키 이름이나 앞자리만 적으세요.",
                  "The server masks sensitive values before storing, but it is safer never to include them. To point at a key, give its name or prefix only.",
                )}
              </InlineNotice>

              {access.allowed ? null : (
                <InlineNotice tone="warning">
                  {t(
                    "이 화면은 지금 읽기 전용이라 보낼 수 없습니다.",
                    "This screen is read-only right now, so nothing can be sent.",
                  )}
                </InlineNotice>
              )}

              <div className="support-form-row">
                <FormField label={t("분류", "Category")} required>
                  {(control) => (
                    <Select
                      {...control}
                      value={draft.category}
                      onChange={(event) =>
                        setDraft((current) => ({ ...current, category: event.target.value }))
                      }
                    >
                      {feedbackCategories[kind].map((category) => (
                        <option key={category} value={category}>
                          {feedbackCategoryLabel(category, t)}
                        </option>
                      ))}
                    </Select>
                  )}
                </FormField>

                {isInquiry ? null : (
                  <fieldset className="support-rating">
                    <legend>{t("만족도 (선택)", "Rating (optional)")}</legend>
                    <div className="support-rating-stars">
                      {[1, 2, 3, 4, 5].map((value) => (
                        <label
                          key={value}
                          className={cn("support-star", value <= draft.rating && "support-star-on")}
                        >
                          <input
                            type="radio"
                            className="sr-only"
                            name={ratingName}
                            value={value}
                            checked={draft.rating === value}
                            onChange={() => setDraft((current) => ({ ...current, rating: value }))}
                          />
                          <Star aria-hidden="true" />
                          <span className="sr-only">{t(`${String(value)}점`, `${String(value)} of 5`)}</span>
                        </label>
                      ))}
                      {draft.rating > 0 ? (
                        <Button
                          size="small"
                          variant="ghost"
                          onClick={() => setDraft((current) => ({ ...current, rating: 0 }))}
                        >
                          {t("지우기", "Clear")}
                        </Button>
                      ) : null}
                    </div>
                  </fieldset>
                )}
              </div>

              {isInquiry ? (
                <FormField label={t("제목", "Subject")} required error={subjectError}>
                  {(control) => (
                    <Input
                      {...control}
                      ref={subjectRef}
                      value={draft.subject}
                      maxLength={supportLimits.feedbackSubject}
                      autoComplete="off"
                      onChange={(event) =>
                        setDraft((current) => ({ ...current, subject: event.target.value }))
                      }
                    />
                  )}
                </FormField>
              ) : null}

              <FormField
                label={t("내용", "Message")}
                required
                error={
                  secretLike
                    ? t(
                        "API 키나 토큰처럼 보이는 값이 있습니다. 그 부분을 지워야 보낼 수 있습니다.",
                        "The text contains something that looks like an API key or token. Remove it to send.",
                      )
                    : messageError
                }
              >
                {(control) => (
                  <Textarea
                    {...control}
                    ref={messageRef}
                    rows={8}
                    value={draft.message}
                    placeholder={
                      isInquiry
                        ? t(
                            "무엇을 하려 했고 어떤 일이 일어났는지 적어 주세요. 요청 ID가 있으면 함께 적어 주세요.",
                            "What were you trying to do, and what happened? Include the request ID if you have one.",
                          )
                        : t("자유롭게 적어 주세요.", "Write freely.")
                    }
                    onChange={(event) => setDraft((current) => ({ ...current, message: event.target.value }))}
                  />
                )}
              </FormField>
              <p
                className="support-counter"
                data-over={message.length > supportLimits.feedbackMessage ? "true" : undefined}
              >
                <span className="sr-only">{t("글자 수", "Characters")} </span>
                {format.number(message.length)} / {format.number(supportLimits.feedbackMessage)}
              </p>

              {page ? (
                <Checkbox
                  checked={draft.includePage}
                  onChange={(event) =>
                    setDraft((current) => ({ ...current, includePage: event.target.checked }))
                  }
                  label={t("직전에 보던 화면을 함께 보내기", "Include the screen I was on")}
                  description={
                    <>
                      <span className="mono">{page}</span>{" "}
                      {t(
                        "· 어느 화면 이야기인지 운영자가 알 수 있습니다.",
                        "· tells the operators which screen this is about.",
                      )}
                    </>
                  }
                />
              ) : null}

              <div className="support-actions">
                <Button
                  type="submit"
                  variant="primary"
                  disabled={mutation.isPending || !access.allowed || secretLike}
                >
                  <Send aria-hidden="true" />
                  {mutation.isPending
                    ? t("보내는 중", "Sending")
                    : isInquiry
                      ? t("문의 보내기", "Send inquiry")
                      : t("의견 보내기", "Send feedback")}
                </Button>
              </div>
            </form>
          </SectionCard>
        </TabPanel>
      ) : (
        <TabPanel id="history" panelIdPrefix={prefix}>
          <SupportHistory kind={kind} draftKept={dirty} onWrite={() => setTab("write")} />
        </TabPanel>
      )}
    </>
  );
}
