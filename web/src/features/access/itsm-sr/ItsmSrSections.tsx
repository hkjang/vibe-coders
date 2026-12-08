import { srRoutes } from "@/shared/api/domains/itsm-sr.schemas";
import { FormField } from "@/shared/components/form/FormField";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { Checkbox } from "@/shared/components/ui/Checkbox";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { Input } from "@/shared/components/ui/Input";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { Select } from "@/shared/components/ui/Select";
import { Switch } from "@/shared/components/ui/Switch";
import { Textarea } from "@/shared/components/ui/Textarea";

import {
  exampleRequest,
  srRouteInfo,
  storedKeyHostChanged,
  type DraftErrors,
  type ItsmSrDraft,
} from "./itsm-sr-model";

export interface SectionProps {
  draft: ItsmSrDraft;
  errors: DraftErrors;
  update: (patch: Partial<ItsmSrDraft>) => void;
}

/** Whether an SR is required, on which issue routes, and how the input reads. */
export function RequiredSection({ draft, errors, update }: SectionProps): React.JSX.Element {
  return (
    <SectionCard
      title="필수 입력"
      description="API 키를 발급할 때 SR 번호를 받을지, 어느 발급 경로에서 꼭 받을지, 입력란을 어떻게 보여 줄지 정합니다."
    >
      <div className="itsm-sr-stack">
        <Switch
          checked={draft.required}
          label="SR 번호 필수"
          onCheckedChange={(required) => update({ required })}
        />
        <p className="itsm-sr-help">
          {draft.required
            ? "아래에서 고른 경로로 키를 발급할 때 SR 번호가 없으면 발급하지 않습니다. 고르지 않은 경로에서는 선택 입력입니다."
            : "SR 번호는 선택 입력입니다. 입력하면 확인 URL 설정에 따라 확인하고 키에 기록합니다."}
        </p>
        <fieldset
          className="itsm-sr-fieldset"
          aria-describedby={errors.routes ? "itsm-sr-routes-error" : undefined}
        >
          <legend>SR을 꼭 받을 발급 경로</legend>
          <div className="access-scope-grid">
            {srRoutes.map((route) => (
              <Checkbox
                key={route}
                label={srRouteInfo[route].label}
                description={srRouteInfo[route].description}
                checked={draft.routes.includes(route)}
                disabled={!draft.required}
                onChange={(event) =>
                  update({
                    routes: event.target.checked
                      ? [...draft.routes, route]
                      : draft.routes.filter((item) => item !== route),
                  })
                }
              />
            ))}
          </div>
          {errors.routes ? (
            <p className="field-error" id="itsm-sr-routes-error" role="alert">
              {errors.routes}
            </p>
          ) : null}
        </fieldset>
        <div className="form-grid" data-columns="2">
          <FormField
            label="입력란 이름"
            description="발급 화면에 보이는 이름입니다(40자 이하). 비우면 'ITSM SR 번호'입니다."
            error={errors.label}
          >
            {(control) => (
              <Input
                {...control}
                value={draft.label}
                onChange={(event) => update({ label: event.target.value })}
              />
            )}
          </FormField>
          <FormField
            label="입력 예시"
            description="입력란 안에 흐리게 보이는 예시입니다(80자 이하)."
            error={errors.placeholder}
          >
            {(control) => (
              <Input
                {...control}
                value={draft.placeholder}
                onChange={(event) => update({ placeholder: event.target.value })}
              />
            )}
          </FormField>
        </div>
        <FormField
          label="안내 문구"
          description="입력란 아래에 보이는 설명입니다(300자 이하). 예: ITSM 포털에서 승인된 SR 번호를 입력하세요."
          error={errors.helpText}
        >
          {(control) => (
            <Textarea
              {...control}
              rows={2}
              value={draft.helpText}
              onChange={(event) => update({ helpText: event.target.value })}
            />
          )}
        </FormField>
        <FormField
          label="형식 정규식 (선택)"
          description="RE2 정규식입니다. 비우면 형식을 검사하지 않습니다. 예: ^SR-\d{4}-\d{6}$"
          error={errors.pattern}
        >
          {(control) => (
            <Input
              {...control}
              className="mono"
              spellCheck={false}
              value={draft.pattern}
              onChange={(event) => update({ pattern: event.target.value })}
            />
          )}
        </FormField>
        <Checkbox
          label="같은 SR로 사용 중인 키는 하나만"
          description="켜면 이미 사용 중(활성·미만료)인 키가 이 SR을 쓰고 있을 때 새 키를 발급하지 않습니다. 키를 교체하면 새 키가 SR을 이어받으므로 막지 않습니다."
          checked={draft.uniqueActive}
          onChange={(event) => update({ uniqueActive: event.target.checked })}
        />
      </div>
    </SectionCard>
  );
}

/** Where and how the gateway asks the ITSM about an SR. */
export function VerifySection({ draft, errors, update }: SectionProps): React.JSX.Element {
  const usesPlaceholder = draft.url.includes("{sr}");
  return (
    <SectionCard
      title="확인 URL"
      description="키를 발급할 때 게이트웨이가 이 주소로 SR을 물어보고, 응답 JSON의 승인 값이 true 일 때만 발급합니다."
    >
      <div className="itsm-sr-stack">
        <Switch
          checked={draft.verifyEnabled}
          label="ITSM에서 SR 확인"
          onCheckedChange={(verifyEnabled) => update({ verifyEnabled })}
        />
        {!draft.verifyEnabled ? (
          <p className="itsm-sr-help">
            꺼져 있으면 ITSM에 묻지 않고 형식만 확인해 &lsquo;확인 없이 입력&rsquo;으로 기록합니다.
          </p>
        ) : null}
        <FormField
          label="확인 URL"
          description={`http:// 또는 https:// 로 시작하는 전체 주소입니다. {sr} 을 넣으면 그 자리에 SR 번호가 들어갑니다(URL 인코딩). 예: https://itsm.example.com/api/sr/{sr}/status${
            draft.authKeySet
              ? " 저장된 인증 키는 지금 호스트에만 보냅니다. 호스트를 바꾸면 인증을 켠 채로는 키를 다시 입력해야 저장되고, 인증을 끈 채 저장하면 저장된 키가 지워집니다."
              : ""
          }`}
          error={errors.url}
        >
          {(control) => (
            <Input
              {...control}
              className="mono"
              inputMode="url"
              spellCheck={false}
              value={draft.url}
              onChange={(event) => update({ url: event.target.value })}
            />
          )}
        </FormField>
        <div className="form-grid" data-columns="2">
          <FormField label="호출 방식" error={errors.method}>
            {(control) => (
              <Select
                {...control}
                value={draft.method}
                onChange={(event) => update({ method: event.target.value })}
              >
                <option value="GET">GET (쿼리 매개변수)</option>
                <option value="POST">POST (JSON 본문)</option>
              </Select>
            )}
          </FormField>
          <FormField
            label={draft.method === "POST" ? "SR을 담을 본문 필드" : "SR을 담을 쿼리 매개변수"}
            description={
              draft.method === "GET" && usesPlaceholder
                ? "URL에 {sr} 이 있어 매개변수를 따로 붙이지 않습니다."
                : "비우면 sr_id 입니다. 영문·숫자·_ . - 만 씁니다."
            }
            error={errors.srParam}
          >
            {(control) => (
              <Input
                {...control}
                className="mono"
                spellCheck={false}
                placeholder="sr_id"
                value={draft.srParam}
                onChange={(event) => update({ srParam: event.target.value })}
              />
            )}
          </FormField>
          <FormField
            label="시간 제한 (ms)"
            description="500~30,000ms. 넘기면 연결 불가로 봅니다."
            error={errors.timeoutMs}
          >
            {(control) => (
              <Input
                {...control}
                inputMode="numeric"
                value={draft.timeoutMs}
                onChange={(event) => update({ timeoutMs: event.target.value })}
              />
            )}
          </FormField>
          <FormField
            label="승인 여부 경로"
            description="응답 JSON에서 승인 값(true·false)을 읽을 경로입니다. 점으로 잇고 숫자는 배열 순번입니다. 예: result, data.items.0.ok"
            error={errors.resultPath}
          >
            {(control) => (
              <Input
                {...control}
                className="mono"
                spellCheck={false}
                placeholder="result"
                value={draft.resultPath}
                onChange={(event) => update({ resultPath: event.target.value })}
              />
            )}
          </FormField>
          <FormField
            label="거절 사유 경로 (선택)"
            description="거절할 때 사용자에게 보여 줄 메시지의 경로입니다(300자까지 표시). 예: message"
            error={errors.messagePath}
          >
            {(control) => (
              <Input
                {...control}
                className="mono"
                spellCheck={false}
                value={draft.messagePath}
                onChange={(event) => update({ messagePath: event.target.value })}
              />
            )}
          </FormField>
          <FormField
            label="ITSM에 연결할 수 없을 때"
            description="시간 초과, 연결 실패, ITSM의 5xx 응답일 때의 처리입니다. ITSM의 429 응답이나 동시 확인 한도 초과는 어느 쪽이든 발급하지 않습니다."
            error={errors.onError}
          >
            {(control) => (
              <Select
                {...control}
                value={draft.onError}
                onChange={(event) => update({ onError: event.target.value })}
              >
                <option value="reject">발급 거부 (권장)</option>
                <option value="allow">확인 없이 발급</option>
              </Select>
            )}
          </FormField>
        </div>
        {draft.onError === "allow" ? (
          <InlineNotice tone="warning" title="ITSM이 멈추면 확인하지 않은 SR로도 키가 발급됩니다.">
            연결할 수 없을 때는 ITSM에 확인하지 않고 발급하며, 키에는 &lsquo;ITSM 연결 불가로 확인 없이
            발급&rsquo;으로 기록됩니다. 승인되지 않은 SR이나 잘못 입력한 SR로도 키를 받을 수 있으니, 발급 뒤
            감사 기록과 키 목록의 SR 상태를 확인하세요. ITSM이 &lsquo;거절&rsquo;로 답한 경우에는 이 설정과
            상관없이 발급하지 않습니다.
          </InlineNotice>
        ) : null}
        <Checkbox
          label="요청자 정보도 보내기"
          description="requester_id, requester_email, key_name, route 를 함께 보냅니다(GET은 쿼리, POST는 본문). ITSM이 SR 요청자와 발급자를 맞춰 볼 때 씁니다."
          checked={draft.sendRequester}
          onChange={(event) => update({ sendRequester: event.target.checked })}
        />
        <div className="itsm-sr-example">
          <span>보내는 요청 예시</span>
          <pre className="mono">{exampleRequest(draft)}</pre>
        </div>
      </div>
    </SectionCard>
  );
}

/** The authentication header of the check call; the key is write-only. */
export function AuthSection({
  draft,
  errors,
  update,
  disabled,
}: SectionProps & { disabled: boolean }): React.JSX.Element {
  const hostChanged = storedKeyHostChanged(draft);
  const keyInput = (
    <FormField
      label={draft.authKeySet ? "새 인증 키" : "인증 키"}
      description="입력 전용입니다. 저장하면 암호화해 보관하고 다시 보여 주지 않습니다."
      error={errors.authKey}
    >
      {(control) => (
        <Input
          {...control}
          type="password"
          autoComplete="new-password"
          spellCheck={false}
          value={draft.authKey}
          placeholder={
            draft.authKeySet ? "새 키를 입력하면 저장된 키를 바꿉니다" : "ITSM이 준 토큰이나 API 키"
          }
          onChange={(event) =>
            update({
              authKey: event.target.value,
              authKeyAction: draft.authKeySet || event.target.value ? "replace" : "keep",
            })
          }
        />
      )}
    </FormField>
  );
  return (
    <SectionCard
      title="인증"
      description="확인 URL이 인증을 요구하면 호출할 때 붙일 헤더를 정합니다. 키는 저장한 호스트로만 보냅니다."
    >
      <div className="itsm-sr-stack">
        <Switch
          checked={draft.authEnabled}
          label="인증 헤더 붙이기"
          onCheckedChange={(authEnabled) => update({ authEnabled })}
        />
        <div className="form-grid" data-columns="2">
          <FormField label="헤더 이름" description="비우면 Authorization 입니다." error={errors.authHeader}>
            {(control) => (
              <Input
                {...control}
                className="mono"
                spellCheck={false}
                placeholder="Authorization"
                value={draft.authHeader}
                onChange={(event) => update({ authHeader: event.target.value })}
              />
            )}
          </FormField>
          <FormField
            label="앞에 붙일 말"
            description="예: Bearer, Basic. 비우면 키만 보냅니다."
            error={errors.authScheme}
          >
            {(control) => (
              <Input
                {...control}
                className="mono"
                spellCheck={false}
                value={draft.authScheme}
                onChange={(event) => update({ authScheme: event.target.value })}
              />
            )}
          </FormField>
        </div>
        <p className="itsm-sr-help">
          보내는 헤더:{" "}
          <code>
            {draft.authHeader.trim() || "Authorization"}:{" "}
            {draft.authScheme.trim() ? `${draft.authScheme.trim()} ` : ""}••••••
          </code>
        </p>
        <div className="itsm-sr-key" role="group" aria-label="저장된 인증 키">
          {draft.authKeySet ? (
            <Badge tone={draft.authKeyAction === "clear" ? "warning" : "success"}>
              {draft.authKeyAction === "clear" ? "저장하면 키를 지움" : "저장된 키 있음"}
            </Badge>
          ) : (
            <Badge tone="muted">저장된 키 없음</Badge>
          )}
          {draft.authKeySet ? (
            <span className="itsm-sr-help">키 값은 보안을 위해 다시 표시하지 않습니다.</span>
          ) : null}
          {draft.authKeySet && draft.authKeyAction === "keep" ? (
            <>
              <Button
                size="small"
                disabled={disabled}
                onClick={() => update({ authKeyAction: "replace", authKey: "" })}
              >
                키 교체
              </Button>
              <Button
                size="small"
                variant="danger"
                disabled={disabled}
                onClick={() => update({ authKeyAction: "clear", authKey: "" })}
              >
                키 지우기
              </Button>
            </>
          ) : null}
          {draft.authKeySet && draft.authKeyAction !== "keep" ? (
            <Button
              size="small"
              disabled={disabled}
              onClick={() => update({ authKeyAction: "keep", authKey: "" })}
            >
              {draft.authKeyAction === "clear" ? "지우기 취소" : "교체 취소"}
            </Button>
          ) : null}
        </div>
        {hostChanged && draft.authEnabled ? (
          <InlineNotice tone="warning" title="확인 URL의 호스트가 바뀌었습니다.">
            저장된 인증 키는 원래 호스트에만 보냅니다. 새 주소에 보낼 키를 &lsquo;키 교체&rsquo;로 다시
            입력하거나, 인증을 끄거나 키를 지우세요.
          </InlineNotice>
        ) : hostChanged ? (
          <InlineNotice tone="warning" title="저장하면 저장된 인증 키가 지워집니다.">
            확인 URL의 호스트가 바뀌었고 인증이 꺼져 있습니다. 이대로 저장하면 원래 호스트용으로 저장된 키를
            서버가 지웁니다. 새 호스트에도 인증이 필요하면 인증을 켜고 키를 다시 입력하세요.
          </InlineNotice>
        ) : null}
        {!draft.authKeySet || draft.authKeyAction === "replace" ? keyInput : null}
        {draft.authKeySet && draft.authKeyAction === "keep" && errors.authKey ? (
          <p className="field-error" role="alert">
            {errors.authKey}
          </p>
        ) : null}
      </div>
    </SectionCard>
  );
}
