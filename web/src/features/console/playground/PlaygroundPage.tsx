import * as DialogPrimitive from "@radix-ui/react-dialog";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, KeyRound, MessagesSquare, SlidersHorizontal, Trash2, X } from "lucide-react";
import { useCallback, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { Link } from "react-router";

import { useAuth } from "@/app/auth/AuthProvider";
import { QueryFailure } from "@/features/console/docs/QueryFailure";
import { apiClient } from "@/shared/api/client";
import { playgroundLimits } from "@/shared/api/domains/console-playground";
import { endpoints } from "@/shared/api/endpoints";
import { PageHeader } from "@/shared/components/page/PageHeader";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Button } from "@/shared/components/ui/Button";
import { ConfirmDialog } from "@/shared/components/ui/ConfirmDialog";
import { EmptyState } from "@/shared/components/ui/EmptyState";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useSearchState } from "@/shared/hooks/use-search-state";
import { useLocaleFormat, useT } from "@/shared/i18n";
import { useDraftGuard } from "@/shared/unsaved/use-draft-guard";

import { ChatLog } from "./ChatLog";
import { Composer } from "./Composer";
import { SettingsPanel } from "./SettingsPanel";
import { playgroundRouteId, type PlaygroundFailure } from "./playground-stream";
import {
  defaultChatSettings,
  usePlaygroundChat,
  type ChatSettings,
  type TunableSettings,
} from "./use-playground-chat";
import "./playground.css";

const narrowQuery = "(max-width: 63.9375rem)";
const stickThreshold = 48;

function subscribeNarrow(notify: () => void): () => void {
  const media = window.matchMedia(narrowQuery);
  media.addEventListener("change", notify);
  return () => media.removeEventListener("change", notify);
}
const isNarrow = (): boolean => window.matchMedia(narrowQuery).matches;

export function PlaygroundPage(): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  const auth = useAuth();
  const client = useQueryClient();
  const [params, update] = useSearchState();
  const narrow = useSyncExternalStore(subscribeNarrow, isNarrow, () => false);

  const catalog = useQuery({
    queryKey: ["console", "playground", "models", auth.user?.id ?? ""],
    queryFn: ({ signal }) =>
      apiClient.request(endpoints.domains.consolePlayground.models, { signal, routeId: playgroundRouteId }),
    staleTime: 60_000,
    retry: false,
  });
  const models = catalog.data?.models ?? [];
  const keys = catalog.data?.keys ?? [];

  // The address names a model and a key; anything the server does not list is ignored.
  const requestedModel = params.get("model") ?? "";
  const model =
    models.find((candidate) => candidate.id === requestedModel)?.id ??
    models.find((candidate) => candidate.id === catalog.data?.default_model)?.id ??
    models[0]?.id ??
    "";
  // The shared route guard drops any parameter literally named `key` (it reads as a
  // credential name), so the selection is written as `api_key_id`, the name the
  // console already uses for a key's identifier. `key` is still read, should a
  // link carry it past the guard.
  const requestedKey = params.get("api_key_id") ?? params.get("key") ?? "";
  const keyId = keys.find((candidate) => candidate.key_id === requestedKey)?.key_id ?? "";

  const [tunable, setTunable] = useState<TunableSettings>({ ...defaultChatSettings });
  const [draft, setDraft] = useState("");
  const [panelOpen, setPanelOpen] = useState(true);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [confirmClear, setConfirmClear] = useState(false);
  const [noKey, setNoKey] = useState(false);
  const [showJump, setShowJump] = useState(false);

  const onFailure = useCallback(
    (failure: PlaygroundFailure): void => {
      // The key situation changed under us; ask the server again what is usable.
      if (failure.kind === "no_key") setNoKey(true);
      if (failure.kind === "no_key" || failure.kind === "key_not_found" || failure.kind === "scope")
        void client.invalidateQueries({ queryKey: ["console", "playground", "models"] });
    },
    [client],
  );
  const chat = usePlaygroundChat(onFailure);
  const settings: ChatSettings = { ...tunable, model, keyId };
  const latestSettings = useRef(settings);
  useLayoutEffect(() => {
    latestSettings.current = settings;
  });

  const log = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const clearTrigger = useRef<HTMLButtonElement>(null);
  const settingsTrigger = useRef<HTMLButtonElement>(null);
  // Follow the answer only while the reader is at the bottom; scrolling up lets go.
  const stick = useRef(true);
  useLayoutEffect(() => {
    const element = log.current;
    if (element && stick.current) element.scrollTop = element.scrollHeight;
  }, [chat.turns]);
  const onScroll = (): void => {
    const element = log.current;
    if (!element) return;
    const atBottom = element.scrollHeight - element.scrollTop - element.clientHeight <= stickThreshold;
    stick.current = atBottom;
    setShowJump(!atBottom);
  };
  const jumpToLatest = (): void => {
    stick.current = true;
    setShowJump(false);
    const element = log.current;
    if (element) element.scrollTop = element.scrollHeight;
  };

  const blockedReason = catalog.data && !catalog.data.can_chat ? catalog.data.reason || "unknown" : undefined;
  const blocked = blockedReason ?? (noKey ? "no_key" : undefined);
  const noModels = Boolean(catalog.data?.can_chat) && models.length === 0;
  const canSend = Boolean(catalog.data) && !blocked && model !== "";

  // An unsent message or an answer still arriving is what leaving would lose. A
  // running answer counts as a draft, not as a save in progress, so the user may
  // still choose to leave (which stops reading it).
  const { clear: clearChat } = chat;
  const discard = useCallback((): void => {
    clearChat();
    setDraft("");
  }, [clearChat]);
  useDraftGuard({
    dirty: draft.trim() !== "" || chat.running,
    keepMounted: true,
    // The model and the key live in the query string; changing them keeps everything.
    keepsDraftOnSamePage: true,
    onDiscard: discard,
  });

  const send = (): void => {
    if (!canSend) return;
    stick.current = true;
    setShowJump(false);
    // A refused send (too long a conversation) keeps the text in the box.
    if (chat.send(draft.trim(), settings)) setDraft("");
    input.current?.focus();
  };
  const { regenerate: regenerateChat } = chat;
  const regenerate = useCallback((): void => {
    stick.current = true;
    regenerateChat(latestSettings.current);
  }, [regenerateChat]);

  const settingsPanel = (
    <SettingsPanel
      models={models}
      keys={keys}
      model={model}
      keyId={keyId}
      settings={tunable}
      disabled={!catalog.data}
      onModel={(next) => update({ model: next })}
      onKey={(next) => update({ api_key_id: next || undefined, key: undefined })}
      onSettings={setTunable}
    />
  );
  const settingsTitle = t("대화 설정", "Chat settings");

  return (
    <div className="page-stack playground-page">
      <PageHeader
        showStatus={false}
        title={t("플레이그라운드", "Playground")}
        description={t(
          "내 키의 권한과 한도 그대로 모델과 대화해 봅니다. 여기서 보낸 요청도 사용량과 비용에 잡힙니다.",
          "Chat with a model under your own key's scopes and limits. Requests sent here count toward usage and cost.",
        )}
        status="preview"
        actions={
          <>
            <Button
              ref={clearTrigger}
              disabled={chat.turns.length === 0}
              onClick={() => setConfirmClear(true)}
            >
              <Trash2 aria-hidden="true" /> {t("대화 지우기", "Clear conversation")}
            </Button>
            <Button
              ref={settingsTrigger}
              aria-expanded={narrow ? sheetOpen : panelOpen}
              aria-controls={!narrow && panelOpen ? "playground-settings" : undefined}
              onClick={() => (narrow ? setSheetOpen(true) : setPanelOpen((open) => !open))}
            >
              <SlidersHorizontal aria-hidden="true" /> {t("설정", "Settings")}
            </Button>
          </>
        }
      />

      {catalog.isError ? (
        <QueryFailure
          error={catalog.error}
          hasData={Boolean(catalog.data)}
          title={t("모델 목록을 불러오지 못했습니다.", "The model list could not be loaded.")}
          onRetry={() => void catalog.refetch()}
        />
      ) : null}

      {catalog.isPending ? (
        <LoadingState label={t("플레이그라운드를 준비하는 중입니다.", "Preparing the playground.")} />
      ) : catalog.data ? (
        <div className="playground" data-panel={!narrow && panelOpen ? "open" : "closed"}>
          <section className="playground-chat" aria-labelledby="playground-chat-title">
            <h2 id="playground-chat-title" className="sr-only">
              {t("대화", "Conversation")}
            </h2>
            <div
              ref={log}
              className="playground-log"
              role="log"
              aria-live="off"
              aria-label={t("대화 내용", "Messages")}
              tabIndex={0}
              onScroll={onScroll}
            >
              {chat.turns.length > 0 ? (
                <ChatLog turns={chat.turns} running={chat.running} onRegenerate={regenerate} />
              ) : blocked || noModels ? null : (
                <EmptyState
                  icon={<MessagesSquare aria-hidden="true" />}
                  title={t("무엇이든 물어보세요.", "Ask anything.")}
                  description={
                    <>
                      {t("지금 모델: ", "Current model: ")}
                      <span className="mono">{model}</span>
                      <br />
                      {t(
                        "대화는 이 화면에만 있고, 화면을 떠나면 사라집니다.",
                        "The conversation lives only on this screen and is gone when you leave.",
                      )}
                    </>
                  }
                />
              )}
              {blocked ? <BlockedState reason={blocked} /> : null}
              {noModels && !blocked ? (
                <EmptyState
                  title={t("쓸 수 있는 모델이 없습니다.", "No model is available to you.")}
                  description={t(
                    "내 키에 허용된 모델이 없습니다. 관리자에게 모델 허용을 요청하세요.",
                    "Your keys allow no model. Ask an administrator to allow one.",
                  )}
                />
              ) : null}
            </div>

            {showJump && chat.turns.length > 0 ? (
              <Button className="playground-jump" size="small" onClick={jumpToLatest}>
                <ArrowDown aria-hidden="true" /> {t("최신 메시지로", "Jump to latest")}
              </Button>
            ) : null}

            <p className="sr-only" role="status">
              {chat.running
                ? t("답변을 받는 중입니다.", "Receiving the answer.")
                : chat.turns.at(-1)?.status === "done"
                  ? t("답변이 완료되었습니다.", "The answer is complete.")
                  : ""}
            </p>

            {chat.refusal ? (
              <InlineNotice
                className="playground-refusal"
                tone="warning"
                actions={
                  <Button size="small" onClick={chat.dismissRefusal}>
                    {t("닫기", "Dismiss")}
                  </Button>
                }
              >
                {chat.refusal === "too_many_messages"
                  ? t(
                      `한 대화는 메시지 ${format.number(playgroundLimits.messages)}개까지입니다. 대화를 지우고 새로 시작하세요.`,
                      `A conversation holds up to ${format.number(playgroundLimits.messages)} messages. Clear it and start a new one.`,
                    )
                  : t(
                      "대화가 너무 깁니다(1MB 초과). 대화를 지우거나 메시지를 줄여 주세요.",
                      "The conversation is too large (over 1 MB). Clear it or shorten the message.",
                    )}
              </InlineNotice>
            ) : null}

            <Composer
              value={draft}
              running={chat.running}
              disabled={!canSend}
              inputRef={input}
              onChange={setDraft}
              onSend={send}
              onStop={chat.stop}
            />
          </section>

          {!narrow && panelOpen ? (
            <aside id="playground-settings" className="playground-settings" aria-label={settingsTitle}>
              <h2>{settingsTitle}</h2>
              {settingsPanel}
            </aside>
          ) : null}
        </div>
      ) : null}

      <DialogPrimitive.Root open={narrow && sheetOpen} onOpenChange={setSheetOpen}>
        <DialogPrimitive.Portal>
          <DialogPrimitive.Overlay className="dialog-overlay" />
          <DialogPrimitive.Content
            className="playground-sheet"
            aria-describedby={undefined}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              settingsTrigger.current?.focus();
            }}
          >
            <header className="playground-sheet-header">
              <DialogPrimitive.Title>{settingsTitle}</DialogPrimitive.Title>
              <DialogPrimitive.Close asChild>
                <Button variant="ghost" size="icon" aria-label={t("설정 닫기", "Close settings")}>
                  <X aria-hidden="true" />
                </Button>
              </DialogPrimitive.Close>
            </header>
            <div className="playground-sheet-body">{settingsPanel}</div>
          </DialogPrimitive.Content>
        </DialogPrimitive.Portal>
      </DialogPrimitive.Root>

      <ConfirmDialog
        open={confirmClear}
        onOpenChange={setConfirmClear}
        // Once cleared, the button is disabled; the message box is where a new chat starts.
        returnFocusRef={chat.turns.length > 0 ? clearTrigger : input}
        tone="danger"
        title={t("대화를 지울까요?", "Clear the conversation?")}
        description={t(
          "이 화면의 메시지가 모두 사라지고 되돌릴 수 없습니다. 이미 보낸 요청의 사용량과 로그는 남습니다.",
          "Every message on this screen is removed and cannot be brought back. Usage and logs of requests already sent remain.",
        )}
        confirmLabel={t("지우기", "Clear")}
        cancelLabel={t("취소", "Cancel")}
        onConfirm={() => {
          chat.clear();
          setNoKey(false);
          stick.current = true;
          setShowJump(false);
        }}
      />
    </div>
  );
}

function BlockedState({ reason }: { reason: string }): React.JSX.Element {
  const t = useT();
  const keysLink = (
    <Link className="button button-primary button-default" to="/console/keys">
      <KeyRound aria-hidden="true" /> {t("API 키로 이동", "Go to API keys")}
    </Link>
  );
  if (reason === "no_key")
    return (
      <EmptyState
        icon={<KeyRound aria-hidden="true" />}
        title={t("API 키가 필요합니다.", "You need an API key.")}
        description={t(
          "플레이그라운드는 내 키로 요청을 보냅니다. 사용할 수 있는 키가 없으니 먼저 키를 발급하세요.",
          "The playground sends requests with one of your keys. You have none that can be used, so issue one first.",
        )}
        actions={keysLink}
      />
    );
  if (reason === "scope_missing")
    return (
      <EmptyState
        icon={<KeyRound aria-hidden="true" />}
        title={t("채팅 권한이 있는 키가 없습니다.", "None of your keys may chat.")}
        description={t(
          "키에 채팅 권한(chat:completion)이 있어야 합니다. 키 권한을 수정하거나 새 키를 발급하세요.",
          "A key needs the chat scope (chat:completion). Edit a key's scopes or issue a new key.",
        )}
        actions={keysLink}
      />
    );
  return (
    <EmptyState
      title={t("지금은 대화할 수 없습니다.", "Chat is not available right now.")}
      description={t(
        "키 상태를 확인하거나 관리자에게 문의하세요.",
        "Check your keys or ask an administrator.",
      )}
      actions={keysLink}
    />
  );
}
