import { ArrowUp, Square } from "lucide-react";
import { useLayoutEffect, useRef, type KeyboardEvent } from "react";

import { Button } from "@/shared/components/ui/Button";
import { useT } from "@/shared/i18n";

interface ComposerProps {
  value: string;
  running: boolean;
  disabled: boolean;
  onChange: (value: string) => void;
  onSend: () => void;
  onStop: () => void;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
}

const maxHeight = 220;

/**
 * Message box. Enter sends and Shift+Enter breaks the line, except while an input
 * method is composing: the Enter that confirms a Korean syllable must not send.
 */
export function Composer({
  disabled,
  inputRef,
  onChange,
  onSend,
  onStop,
  running,
  value,
}: ComposerProps): React.JSX.Element {
  const t = useT();
  const composing = useRef(false);

  // Grow with the text up to a limit, then scroll inside.
  useLayoutEffect(() => {
    const element = inputRef.current;
    if (!element) return;
    element.style.height = "auto";
    element.style.height = `${String(Math.min(element.scrollHeight, maxHeight))}px`;
  }, [inputRef, value]);

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>): void => {
    if (event.key !== "Enter" || event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return;
    // `isComposing` covers Chrome and Firefox; keyCode 229 covers Safari, which ends
    // the composition just before this keydown.
    if (composing.current || event.nativeEvent.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    if (!running && !disabled) onSend();
  };

  return (
    <form
      className="playground-composer"
      aria-label={t("메시지 입력", "Message")}
      onSubmit={(event) => {
        event.preventDefault();
        if (!running && !disabled) onSend();
      }}
    >
      <label className="sr-only" htmlFor="playground-message">
        {t("메시지", "Message")}
      </label>
      <textarea
        id="playground-message"
        ref={inputRef}
        className="playground-input"
        rows={1}
        value={value}
        disabled={disabled}
        aria-describedby="playground-hint"
        placeholder={t("메시지를 입력하세요", "Type a message")}
        onChange={(event) => onChange(event.target.value)}
        onKeyDown={onKeyDown}
        onCompositionStart={() => {
          composing.current = true;
        }}
        onCompositionEnd={() => {
          composing.current = false;
        }}
      />
      {/* Separate keys: reusing one element would turn the clicked stop button into
          the submit button before the click's default action, sending the draft. */}
      {running ? (
        <Button
          key="stop"
          type="button"
          variant="secondary"
          size="icon"
          className="playground-send"
          aria-label={t("답변 중지", "Stop answering")}
          title={t("답변 중지", "Stop answering")}
          onClick={onStop}
        >
          <Square aria-hidden="true" />
        </Button>
      ) : (
        <Button
          key="send"
          type="submit"
          variant="primary"
          size="icon"
          className="playground-send"
          aria-label={t("보내기", "Send")}
          title={t("보내기", "Send")}
          disabled={disabled || value.trim() === ""}
        >
          <ArrowUp aria-hidden="true" />
        </Button>
      )}
      <p id="playground-hint" className="playground-hint">
        {t("Enter 전송 · Shift+Enter 줄바꿈", "Enter to send · Shift+Enter for a new line")}
      </p>
    </form>
  );
}
