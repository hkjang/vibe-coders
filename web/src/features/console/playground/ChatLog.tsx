import { RotateCcw, Square } from "lucide-react";
import { memo } from "react";
import { Link } from "react-router";

import { CopyTextButton } from "@/features/console/docs/CodeSnippet";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useLocaleFormat, useT } from "@/shared/i18n";

import { messageSegments } from "./message-segments";
import { durationText, failureCopy } from "./playground-copy";
import type { ChatTurn, TurnMetrics } from "./use-playground-chat";

interface ChatLogProps {
  turns: readonly ChatTurn[];
  running: boolean;
  onRegenerate: () => void;
}

export function ChatLog({ onRegenerate, running, turns }: ChatLogProps): React.JSX.Element {
  const lastAssistant = turns.at(-1)?.role === "assistant" ? turns.at(-1)?.id : undefined;
  return (
    <ol className="playground-turns">
      {turns.map((turn) => (
        <Turn
          key={turn.id}
          turn={turn}
          canRegenerate={!running && turn.id === lastAssistant}
          onRegenerate={onRegenerate}
        />
      ))}
    </ol>
  );
}

const Turn = memo(function Turn({
  canRegenerate,
  onRegenerate,
  turn,
}: {
  turn: ChatTurn;
  canRegenerate: boolean;
  onRegenerate: () => void;
}): React.JSX.Element {
  const t = useT();
  if (turn.role === "user") {
    return (
      <li className="playground-turn playground-turn-user">
        <span className="sr-only">{t("나", "You")}</span>
        <div className="playground-bubble">
          <p className="playground-text">{turn.content}</p>
        </div>
        <div className="playground-turn-actions">
          <CopyTextButton compact label={t("내 메시지 복사", "Copy my message")} value={turn.content} />
        </div>
      </li>
    );
  }
  const streaming = turn.status === "streaming";
  const copy = turn.failure ? failureCopy(turn.failure, t, turn.content !== "") : undefined;
  return (
    <li className="playground-turn playground-turn-assistant" aria-busy={streaming}>
      <span className="sr-only">{t("모델", "Model")}</span>
      {turn.content !== "" || streaming ? (
        <div className="playground-bubble">
          <AssistantText content={turn.content} />
          {streaming ? (
            <span className="playground-caret" role="img" aria-label={t("답변 작성 중", "Answering")} />
          ) : null}
        </div>
      ) : null}
      {copy ? (
        <InlineNotice
          className="playground-failure"
          tone={copy.tone}
          title={copy.title}
          actions={
            <>
              {copy.keys ? (
                <Link className="button button-secondary button-small" to="/console/keys">
                  {t("API 키 열기", "Open API keys")}
                </Link>
              ) : null}
              {copy.retry && canRegenerate ? (
                <Button size="small" onClick={onRegenerate}>
                  <RotateCcw aria-hidden="true" /> {t("다시 시도", "Try again")}
                </Button>
              ) : null}
            </>
          }
        >
          {copy.detail}
          {turn.failure?.requestId ? (
            <span className="request-id">
              {" "}
              {t("요청 ID", "Request ID")}: {turn.failure.requestId}
            </span>
          ) : null}
        </InlineNotice>
      ) : null}
      {streaming ? null : (
        <div className="playground-turn-footer">
          {turn.status === "stopped" ? (
            <Badge tone="muted">
              <Square aria-hidden="true" /> {t("중지됨", "Stopped")}
            </Badge>
          ) : null}
          {turn.metrics ? <Metrics metrics={turn.metrics} /> : null}
          <span className="playground-turn-actions">
            {turn.content !== "" ? (
              <CopyTextButton compact label={t("답변 복사", "Copy answer")} value={turn.content} />
            ) : null}
            {canRegenerate && !copy ? (
              <Button
                size="icon"
                variant="ghost"
                aria-label={t("답변 다시 생성", "Regenerate answer")}
                title={t("답변 다시 생성", "Regenerate answer")}
                onClick={onRegenerate}
              >
                <RotateCcw aria-hidden="true" />
              </Button>
            ) : null}
          </span>
        </div>
      )}
    </li>
  );
});

function Metrics({ metrics }: { metrics: TurnMetrics }): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  const { usage } = metrics;
  const logs = metrics.requestId
    ? `/console/logs?q=${encodeURIComponent(metrics.requestId)}`
    : "/console/logs";
  return (
    <p className="playground-metrics">
      <span>
        {t("응답 시간", "Latency")} <strong>{durationText(metrics.latencyMs, t, format)}</strong>
      </span>
      {metrics.firstTokenMs !== undefined ? (
        <span>
          {t("첫 토큰", "First token")} <strong>{durationText(metrics.firstTokenMs, t, format)}</strong>
        </span>
      ) : null}
      {usage.promptTokens !== undefined || usage.completionTokens !== undefined ? (
        <span>
          {t("토큰", "Tokens")}{" "}
          <strong>
            {t(
              `입력 ${format.number(usage.promptTokens)} · 출력 ${format.number(usage.completionTokens)}`,
              `${format.number(usage.promptTokens)} in · ${format.number(usage.completionTokens)} out`,
            )}
          </strong>
        </span>
      ) : null}
      <span className="mono">{metrics.model}</span>
      <Link to={logs}>{t("로그에서 보기", "View in logs")}</Link>
    </p>
  );
}

/** Plain text with line breaks kept, and fenced code as monospace blocks. Never HTML. */
const AssistantText = memo(function AssistantText({ content }: { content: string }): React.JSX.Element {
  const t = useT();
  return (
    <>
      {messageSegments(content).map((segment, index) =>
        segment.kind === "text" ? (
          <p key={index} className="playground-text">
            {segment.text}
          </p>
        ) : (
          <figure key={index} className="playground-code">
            <figcaption>
              <span>{segment.language || t("코드", "code")}</span>
              <CopyTextButton label={t("코드 복사", "Copy code")} value={segment.text} />
            </figcaption>
            <pre tabIndex={0} role="region" aria-label={t("코드 블록", "Code block")}>
              <code>{segment.text}</code>
            </pre>
          </figure>
        ),
      )}
    </>
  );
});
