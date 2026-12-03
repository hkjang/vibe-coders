import { RefreshCw, Search, SlidersHorizontal } from "lucide-react";
import { useRef, useState } from "react";

import { useAuth } from "@/app/auth/AuthProvider";
import { QueryNotice } from "@/features/access/access-ui";
import {
  limitKeySorts,
  limitUserSorts,
  type LimitKeyRow,
  type LimitUserRow,
} from "@/shared/api/domains/limits-admin";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { EmptyState } from "@/shared/components/ui/EmptyState";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { Input } from "@/shared/components/ui/Input";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { Select } from "@/shared/components/ui/Select";
import { Toolbar } from "@/shared/components/ui/Toolbar";
import type { FeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { pageFromParam, useSearchState } from "@/shared/hooks/use-search-state";
import { containsPotentialSecret, secretSearchMessage } from "@/shared/security/secrets";
import { formatKRW, formatNumber } from "@/shared/utils/format";

import { LimitBulkDialog } from "./LimitBulkDialog";
import { RateCell, SpendCell, ThrottledCell } from "./LimitCells";
import { LimitDetailSheet } from "./LimitDetailSheet";
import { describeRate, type LimitScope } from "./limits-model";
import {
  limitsPageSize,
  useLimitKeys,
  useLimitTeams,
  useLimitUsers,
  type LimitWrites,
} from "./use-limits-admin";

interface LimitTargetsTabProps {
  scope: LimitScope;
  owner: FeatureReadOwner;
  writes: LimitWrites;
}

const sortLabels: Record<string, string> = {
  "-spend_ratio": "한도 사용률 높은 순",
  "-spend": "이번 달 지출 많은 순",
  "-throttled": "429 많은 순",
  email: "이메일 순",
  name: "이름 순",
  team: "팀 순",
  "-keys": "키 많은 순",
  owner: "소유자 순",
  "-budget": "요청당 상한 높은 순",
  "-created_at": "최근 만든 순",
};
const userSortOptions = ["-spend_ratio", "-spend", "-throttled", "email", "name", "team", "-keys"] as const;
const keySortOptions = [
  "-spend_ratio",
  "-spend",
  "-throttled",
  "name",
  "owner",
  "team",
  "-budget",
  "-created_at",
] as const;

type Row = { kind: "user"; row: LimitUserRow } | { kind: "api_key"; row: LimitKeyRow };

/** The 사용자 and API 키 tabs: a page of targets, selection, bulk edit and the detail sheet. */
export function LimitTargetsTab({ owner, scope, writes }: LimitTargetsTabProps): React.JSX.Element {
  const auth = useAuth();
  const [params, update] = useSearchState();
  const sortOptions: readonly string[] = scope === "user" ? userSortOptions : keySortOptions;
  const allowedSorts: readonly string[] = scope === "user" ? limitUserSorts : limitKeySorts;
  const rawSort = params.get("sort") ?? "";
  const sort = allowedSorts.includes(rawSort.replace(/^-/u, "")) ? rawSort : "-spend_ratio";
  const q = (params.get("q") ?? "").slice(0, 200);
  const team = (params.get("team") ?? "").slice(0, 256);
  const userFilter = scope === "api_key" ? (params.get("user") ?? "").slice(0, 256) : "";
  const page = pageFromParam(params.get("page"));
  const itemId = params.get("item") ?? "";
  const base = {
    ...(q ? { q } : {}),
    ...(team ? { team } : {}),
    sort,
    limit: limitsPageSize,
    offset: (page - 1) * limitsPageSize,
  };
  const users = useLimitUsers(owner, base, scope === "user");
  const keys = useLimitKeys(
    owner,
    { ...base, ...(userFilter ? { user: userFilter } : {}) },
    scope === "api_key",
  );
  const teams = useLimitTeams(owner, !writes.teamAdmin);
  const list = scope === "user" ? users : keys;
  const rows: Row[] =
    scope === "user"
      ? (users.data?.rows ?? []).map((row) => ({ kind: "user", row }))
      : (keys.data?.rows ?? []).map((row) => ({ kind: "api_key", row }));
  const total = list.data?.total ?? 0;
  const pages = Math.max(Math.ceil(total / limitsPageSize), 1);
  const idOf = (row: Row): string => (row.kind === "user" ? row.row.user.id : row.row.key.id);
  const labelOf = (row: Row): string =>
    row.kind === "user" ? row.row.user.email || row.row.user.id : row.row.key.name || row.row.key.id;

  // The search box is a draft until submitted; a new address (back, link) resets it.
  const [search, setSearch] = useState({ source: q, text: q });
  if (search.source !== q) setSearch({ source: q, text: q });
  const [searchError, setSearchError] = useState("");

  // The selection survives paging so a bulk change can span pages. The tab is mounted
  // per scope, so a selection never mixes users and keys.
  const [selected, setSelected] = useState<ReadonlyMap<string, string>>(new Map());
  const toggle = (row: Row, on: boolean): void => {
    const next = new Map(selected);
    if (on) next.set(idOf(row), labelOf(row));
    else next.delete(idOf(row));
    setSelected(next);
  };
  const pageIds = rows.map(idOf);
  const allOnPage = pageIds.length > 0 && pageIds.every((id) => selected.has(id));
  const togglePage = (on: boolean): void => {
    const next = new Map(selected);
    for (const row of rows) {
      if (on) next.set(idOf(row), labelOf(row));
      else next.delete(idOf(row));
    }
    setSelected(next);
  };
  const [bulkOpen, setBulkOpen] = useState(false);
  const bulkTrigger = useRef<HTMLButtonElement | null>(null);
  const rowTrigger = useRef<HTMLElement | null>(null);
  const open = (id: string, trigger: HTMLElement): void => {
    rowTrigger.current = trigger;
    update({ item: id }, { replace: false });
  };
  const filtered = Boolean(q || team || userFilter);
  const noun = scope === "user" ? "사용자" : "키";
  const defaults = list.data?.defaults;

  return (
    <>
      <SectionCard
        title={scope === "user" ? "사용자별 한도" : "API 키별 한도"}
        description={
          scope === "user"
            ? "사용자의 모든 키를 합친 지출과 사용자에게 걸린 속도 제한입니다. 행을 열어 바꿉니다."
            : "키마다 걸린 지출 한도, 요청당 상한과 속도 제한입니다. 행을 열어 바꿉니다."
        }
        actions={
          <Button size="small" disabled={list.isFetching} onClick={() => void list.refetch()}>
            <RefreshCw aria-hidden="true" /> 새로고침
          </Button>
        }
      >
        <Toolbar label={`${noun} 필터`}>
          <form
            className="limits-search"
            role="search"
            aria-label={`${noun} 검색`}
            onSubmit={(event) => {
              event.preventDefault();
              const next = search.text.trim();
              if (next && containsPotentialSecret(next, auth.credentialPrefixes)) {
                setSearchError(secretSearchMessage);
                return;
              }
              setSearchError("");
              update({ q: next || undefined, page: undefined });
            }}
          >
            <label className="limits-filter">
              <span>검색</span>
              <Input
                type="search"
                value={search.text}
                maxLength={200}
                placeholder={scope === "user" ? "이메일, 이름, 팀" : "키 이름, ID, 소유자, 팀"}
                aria-invalid={searchError ? true : undefined}
                onChange={(event) => setSearch({ source: q, text: event.target.value })}
              />
            </label>
            <Button type="submit">
              <Search aria-hidden="true" /> 검색
            </Button>
          </form>
          {writes.teamAdmin ? null : (
            <label className="limits-filter">
              <span>팀</span>
              <Select
                value={team}
                onChange={(event) => update({ team: event.target.value || undefined, page: undefined })}
              >
                <option value="">전체 팀</option>
                {(teams.data ?? []).map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name || t.id}
                  </option>
                ))}
              </Select>
            </label>
          )}
          <label className="limits-filter">
            <span>정렬</span>
            <Select value={sort} onChange={(event) => update({ sort: event.target.value, page: undefined })}>
              {sortOptions.map((value) => (
                <option key={value} value={value}>
                  {sortLabels[value] ?? value}
                </option>
              ))}
            </Select>
          </label>
        </Toolbar>
        {searchError ? (
          <p className="field-error" role="alert">
            {searchError}
          </p>
        ) : null}
        {userFilter ? (
          <InlineNotice
            tone="info"
            actions={
              <Button size="small" onClick={() => update({ user: undefined, page: undefined })}>
                모든 키 보기
              </Button>
            }
          >
            한 사용자의 키만 보고 있습니다.
          </InlineNotice>
        ) : null}
        {defaults ? (
          <p className="limits-muted limits-defaults-line">
            기본 속도 제한: 키마다 RPM {describeRate(defaults.key_rpm)} · TPM {describeRate(defaults.key_tpm)}
          </p>
        ) : null}

        <div className="limits-selection-bar" aria-live="polite">
          <span>
            {selected.size > 0
              ? `${formatNumber(selected.size)}개 선택됨`
              : `${noun}를 골라 한꺼번에 바꿀 수 있습니다.`}
          </span>
          {selected.size > 0 ? (
            <Button size="small" onClick={() => setSelected(new Map())}>
              선택 해제
            </Button>
          ) : null}
          <Button
            ref={bulkTrigger}
            size="small"
            variant="primary"
            disabled={selected.size === 0 || !writes.targetAccess.allowed}
            title={writes.targetAccess.reason}
            onClick={() => setBulkOpen(true)}
          >
            <SlidersHorizontal aria-hidden="true" /> 일괄 변경
          </Button>
        </div>

        {list.isError ? (
          <QueryNotice
            error={list.error}
            hasData={Boolean(list.data)}
            label={`${noun} 한도`}
            onRetry={() => void list.refetch()}
          />
        ) : null}

        {list.isPending ? (
          <LoadingState label={`${noun} 한도를 불러오는 중입니다.`} />
        ) : list.data && rows.length === 0 ? (
          <EmptyState
            title={filtered ? "조건에 맞는 대상이 없습니다." : `${noun}가 없습니다.`}
            description={filtered ? "검색어나 팀 필터를 바꿔 보세요." : undefined}
            actions={
              filtered ? (
                <Button
                  onClick={() => update({ q: undefined, team: undefined, user: undefined, page: undefined })}
                >
                  필터 지우기
                </Button>
              ) : undefined
            }
          />
        ) : list.data ? (
          <>
            <div className="data-table-shell">
              <div className="data-table-scroll">
                <table className="data-table limits-table" aria-label={`${noun}별 한도`}>
                  <thead>
                    <tr>
                      <th scope="col" className="limits-check-cell">
                        <input
                          type="checkbox"
                          aria-label="이 페이지 모두 선택"
                          checked={allOnPage}
                          onChange={(event) => togglePage(event.target.checked)}
                        />
                      </th>
                      <th scope="col">{scope === "user" ? "사용자" : "키"}</th>
                      <th scope="col">지출 한도</th>
                      {scope === "api_key" ? <th scope="col">요청당 상한</th> : null}
                      <th scope="col">속도 제한 · 지금 분당</th>
                      <th scope="col">429 (24시간)</th>
                      <th scope="col">
                        <span className="sr-only">작업</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((item) => {
                      const id = idOf(item);
                      const label = labelOf(item);
                      return (
                        <tr key={id} className={id === itemId ? "limits-row-open" : undefined}>
                          <td className="limits-check-cell">
                            <input
                              type="checkbox"
                              aria-label={`${label} 선택`}
                              checked={selected.has(id)}
                              onChange={(event) => toggle(item, event.target.checked)}
                            />
                          </td>
                          {item.kind === "user" ? (
                            <td>
                              <div className="limits-who">
                                <strong>{item.row.user.email || item.row.user.id}</strong>
                                <span className="limits-muted">
                                  {[item.row.user.name, item.row.user.team_name || item.row.user.team_id]
                                    .filter(Boolean)
                                    .join(" · ") || "팀 없음"}
                                  {` · 키 ${formatNumber(item.row.key_count)}개`}
                                </span>
                              </div>
                            </td>
                          ) : (
                            <td>
                              <div className="limits-who">
                                <strong>{item.row.key.name || item.row.key.id}</strong>
                                <span className="limits-muted mono">
                                  {item.row.key.prefix || item.row.key.id}
                                </span>
                                <span className="limits-muted">
                                  {item.row.key.user_email || item.row.key.owner || "소유자 없음"}
                                  {item.row.key.team_name || item.row.key.team
                                    ? ` · ${item.row.key.team_name || item.row.key.team}`
                                    : ""}
                                </span>
                              </div>
                            </td>
                          )}
                          <td>
                            <SpendCell quotas={item.row.quotas} monthSpend={item.row.month_spend_krw} />
                          </td>
                          {item.kind === "api_key" ? (
                            <td>
                              {item.row.key.budget_limit_krw > 0 ? (
                                formatKRW(item.row.key.budget_limit_krw)
                              ) : (
                                <span className="limits-muted">없음</span>
                              )}
                            </td>
                          ) : null}
                          <td>
                            <RateCell rate={item.row.rate_limit} showCurrent />
                          </td>
                          <td>
                            <ThrottledCell count={item.row.rate_limit.throttled_24h} />
                          </td>
                          <td>
                            <Button
                              size="small"
                              aria-label={`${label} 한도 열기`}
                              onClick={(event) => open(id, event.currentTarget)}
                            >
                              열기
                            </Button>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </div>
            <nav className="limits-pagination" aria-label={`${noun} 페이지`}>
              <span>
                전체 {formatNumber(total)}개 · {formatNumber(page)} / {formatNumber(pages)} 페이지
              </span>
              <Button
                size="small"
                disabled={page <= 1 || list.isFetching}
                onClick={() => update({ page: page - 1 <= 1 ? undefined : page - 1 })}
              >
                이전
              </Button>
              <Button
                size="small"
                disabled={page >= pages || list.isFetching}
                onClick={() => update({ page: page + 1 })}
              >
                다음
              </Button>
            </nav>
          </>
        ) : null}
      </SectionCard>

      {itemId ? (
        <LimitDetailSheet
          key={`${scope}:${itemId}`}
          scope={scope}
          id={itemId}
          owner={owner}
          writes={writes}
          returnFocusRef={rowTrigger}
          onClose={() => update({ item: undefined })}
          onOpenKeys={(userId) =>
            update(
              { tab: "keys", user: userId, item: undefined, q: undefined, page: undefined },
              { replace: false },
            )
          }
          onOpenUser={(userId) =>
            update(
              { tab: undefined, item: userId, user: undefined, q: undefined, page: undefined },
              { replace: false },
            )
          }
        />
      ) : null}
      {bulkOpen ? (
        <LimitBulkDialog
          scope={scope}
          targets={selected}
          writes={writes}
          returnFocusRef={bulkTrigger}
          onClose={() => setBulkOpen(false)}
          onApplied={() => {
            setBulkOpen(false);
            setSelected(new Map());
          }}
        />
      ) : null}
      <p className="limits-muted limits-footnote">
        속도 제한 출처: <Badge tone="muted">기본값</Badge> 전역 설정 · <Badge tone="warning">사용자</Badge>{" "}
        사용자 설정 · <Badge tone="info">키</Badge> 키 설정
      </p>
    </>
  );
}
