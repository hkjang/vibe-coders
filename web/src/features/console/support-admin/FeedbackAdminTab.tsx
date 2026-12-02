import { RefreshCw, Search } from "lucide-react";
import { useRef, useState } from "react";

import { useAuth } from "@/app/auth/AuthProvider";
import { QueryNotice } from "@/features/access/access-ui";
import { feedbackCategoryLabel, feedbackStatusOf } from "@/features/console/feedback/support-model";
import {
  feedbackKinds,
  feedbackStatuses,
  type AdminFeedback,
  type AdminFeedbackQuery,
  type FeedbackKind,
  type FeedbackStatus,
} from "@/shared/api/domains/console-support";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { EmptyState } from "@/shared/components/ui/EmptyState";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { Input } from "@/shared/components/ui/Input";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { Select } from "@/shared/components/ui/Select";
import { StatCard, StatGrid } from "@/shared/components/ui/StatCard";
import { Toolbar } from "@/shared/components/ui/Toolbar";
import type { FeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { pageFromParam, useSearchState } from "@/shared/hooks/use-search-state";
import { containsPotentialSecret, secretSearchMessage } from "@/shared/security/secrets";
import { formatDateTime, formatNumber } from "@/shared/utils/format";

import { FeedbackDetailSheet } from "./FeedbackDetailSheet";
import { adminStatusLabels, kindLabels, ko } from "./support-admin-labels";
import {
  feedbackPageSize,
  useAdminFeedback,
  useAdminFeedbackSummary,
  type useSupportAdminWrites,
} from "./use-support-admin";

interface FeedbackAdminTabProps {
  owner: FeatureReadOwner;
  writes: ReturnType<typeof useSupportAdminWrites>;
}

const kindOf = (value: string | null): FeedbackKind | undefined =>
  feedbackKinds.find((kind) => kind === value);
const statusOf = (value: string | null): FeedbackStatus | undefined =>
  feedbackStatuses.find((status) => status === value);

export function FeedbackAdminTab({ owner, writes }: FeedbackAdminTabProps): React.JSX.Element {
  const auth = useAuth();
  const [params, update] = useSearchState();
  const kind = kindOf(params.get("kind"));
  const status = statusOf(params.get("status"));
  const q = (params.get("q") ?? "").slice(0, 200);
  const page = pageFromParam(params.get("page"));
  const itemId = params.get("item") ?? "";
  const query: AdminFeedbackQuery = {
    ...(kind ? { kind } : {}),
    ...(status ? { status } : {}),
    ...(q ? { q } : {}),
    limit: feedbackPageSize,
    offset: (page - 1) * feedbackPageSize,
  };
  const list = useAdminFeedback(owner, query, true);
  const summary = useAdminFeedbackSummary(owner, true);
  const rows = list.data?.rows ?? [];
  const total = list.data?.count ?? 0;
  const pages = Math.max(Math.ceil(total / feedbackPageSize), 1);
  const selected = rows.find((row) => row.id === itemId);
  const rowTrigger = useRef<HTMLElement | null>(null);

  // The search box is a draft until submitted; a new address (back, link) resets it.
  const [search, setSearch] = useState({ source: q, text: q });
  if (search.source !== q) setSearch({ source: q, text: q });
  const [searchError, setSearchError] = useState("");

  const countOf = (matches: (row: { kind: string; status: string }) => boolean): number =>
    (summary.data?.rows ?? []).filter(matches).reduce((sum, row) => sum + row.count, 0);
  const filtered = Boolean(kind || status || q);

  const open = (row: AdminFeedback, trigger: HTMLElement): void => {
    rowTrigger.current = trigger;
    update({ item: row.id }, { replace: false });
  };

  return (
    <>
      <StatGrid label="피드백·문의 요약">
        <StatCard
          label="전체"
          value={summary.data ? formatNumber(summary.data.total) : "—"}
          hint={
            summary.data
              ? `피드백 ${formatNumber(countOf((row) => row.kind === "feedback"))} · 문의 ${formatNumber(countOf((row) => row.kind === "inquiry"))}`
              : undefined
          }
        />
        <StatCard
          label="답변 대기 문의"
          tone={countOf((row) => row.kind === "inquiry" && row.status === "open") > 0 ? "warning" : "default"}
          value={
            summary.data
              ? formatNumber(countOf((row) => row.kind === "inquiry" && row.status === "open"))
              : "—"
          }
          hint="상태가 '접수'인 문의"
        />
        <StatCard
          label="확인 중"
          value={summary.data ? formatNumber(countOf((row) => row.status === "in_progress")) : "—"}
        />
        <StatCard
          label="답변 완료"
          tone="success"
          value={summary.data ? formatNumber(countOf((row) => row.status === "answered")) : "—"}
        />
      </StatGrid>
      {summary.isError ? (
        <QueryNotice
          error={summary.error}
          hasData={Boolean(summary.data)}
          label="요약"
          onRetry={() => void summary.refetch()}
        />
      ) : null}

      <SectionCard
        title="피드백·문의"
        description="사용자가 보낸 의견과 문의입니다. 열어서 답변하고 상태를 바꿉니다."
        actions={
          <Button
            size="small"
            disabled={list.isFetching}
            onClick={() => {
              void list.refetch();
              void summary.refetch();
            }}
          >
            <RefreshCw aria-hidden="true" /> 새로고침
          </Button>
        }
      >
        <Toolbar label="피드백·문의 필터">
          <label className="support-admin-filter">
            <span>종류</span>
            <Select
              value={kind ?? ""}
              onChange={(event) => update({ kind: event.target.value || undefined, page: undefined })}
            >
              <option value="">전체</option>
              {feedbackKinds.map((value) => (
                <option key={value} value={value}>
                  {kindLabels[value]}
                </option>
              ))}
            </Select>
          </label>
          <label className="support-admin-filter">
            <span>상태</span>
            <Select
              value={status ?? ""}
              onChange={(event) => update({ status: event.target.value || undefined, page: undefined })}
            >
              <option value="">전체</option>
              {feedbackStatuses.map((value) => (
                <option key={value} value={value}>
                  {adminStatusLabels[value].label}
                </option>
              ))}
            </Select>
          </label>
          <form
            className="support-admin-search"
            role="search"
            aria-label="피드백·문의 검색"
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
            <label className="support-admin-filter">
              <span>검색</span>
              <Input
                type="search"
                value={search.text}
                maxLength={200}
                placeholder="제목, 내용, 작성자 이메일"
                aria-invalid={searchError ? true : undefined}
                aria-describedby={searchError ? "support-admin-search-error" : undefined}
                onChange={(event) => setSearch({ source: q, text: event.target.value })}
              />
            </label>
            <Button type="submit">
              <Search aria-hidden="true" /> 검색
            </Button>
          </form>
        </Toolbar>
        {searchError ? (
          <p id="support-admin-search-error" className="field-error" role="alert">
            {searchError}
          </p>
        ) : null}

        {list.isError ? (
          <QueryNotice
            error={list.error}
            hasData={Boolean(list.data)}
            label="피드백·문의 목록"
            onRetry={() => void list.refetch()}
          />
        ) : null}

        {list.isPending ? (
          <LoadingState label="피드백·문의를 불러오는 중입니다." />
        ) : list.data && rows.length === 0 ? (
          <EmptyState
            title={filtered ? "조건에 맞는 항목이 없습니다." : "받은 피드백이나 문의가 없습니다."}
            description={
              filtered
                ? "필터를 바꾸거나 검색어를 지워 보세요."
                : "사용자가 콘솔에서 의견이나 문의를 보내면 여기에 쌓입니다."
            }
            actions={
              filtered ? (
                <Button
                  onClick={() =>
                    update({ kind: undefined, status: undefined, q: undefined, page: undefined })
                  }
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
                <table className="data-table support-admin-table" aria-label="피드백·문의 목록">
                  <thead>
                    <tr>
                      <th scope="col">접수</th>
                      <th scope="col">종류</th>
                      <th scope="col">제목·내용</th>
                      <th scope="col">작성자</th>
                      <th scope="col">상태</th>
                      <th scope="col">
                        <span className="sr-only">작업</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((row) => {
                      const state = adminStatusLabels[feedbackStatusOf(row.status)];
                      return (
                        <tr key={row.id} className={row.id === itemId ? "support-admin-row-open" : undefined}>
                          <td className="support-admin-nowrap">{formatDateTime(row.created_at)}</td>
                          <td>
                            <span className="badge-list">
                              <Badge tone={row.kind === "inquiry" ? "info" : "muted"}>
                                {kindLabels[row.kind] ?? row.kind}
                              </Badge>
                              <Badge tone="muted">{feedbackCategoryLabel(row.category, ko)}</Badge>
                            </span>
                          </td>
                          <td className="support-admin-summary-cell">
                            {row.subject ? <strong>{row.subject}</strong> : null}
                            <span>{row.message}</span>
                          </td>
                          <td className="mono">{row.user_email || row.user_id || "—"}</td>
                          <td>
                            <Badge tone={state.tone}>{state.label}</Badge>
                          </td>
                          <td>
                            <Button
                              size="small"
                              aria-label={`${row.subject || kindLabels[row.kind] || "항목"} 열기 (${row.user_email || row.id})`}
                              onClick={(event) => open(row, event.currentTarget)}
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
            <nav className="support-admin-pagination" aria-label="피드백·문의 페이지">
              <span>
                전체 {formatNumber(total)}건 · {formatNumber(page)} / {formatNumber(pages)} 페이지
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

        {itemId && list.data && !selected ? (
          <InlineNotice
            tone="info"
            actions={
              <Button size="small" onClick={() => update({ item: undefined })}>
                닫기
              </Button>
            }
          >
            주소가 가리키는 항목이 이 페이지 목록에 없습니다. 필터나 페이지를 바꿔 찾아보세요.
          </InlineNotice>
        ) : null}
      </SectionCard>

      {selected ? (
        <FeedbackDetailSheet
          key={selected.id}
          row={selected}
          canWrite={writes.feedbackAccess.allowed}
          writeReason={writes.feedbackAccess.reason}
          returnFocusRef={rowTrigger}
          onClose={() => update({ item: undefined })}
          onSave={(body) => writes.updateFeedback.mutateAsync({ id: selected.id, body })}
        />
      ) : null}
    </>
  );
}
