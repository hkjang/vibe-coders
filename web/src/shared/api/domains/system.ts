// system domain endpoints. Declare every server call this domain's screens make
// here with `operation()` from "@/shared/api/endpoint-factory" and a zod schema
// (see "@/shared/api/loose" for legacy responses without a documented shape).
import type {
  DeleteAdminChangeSetsIdData,
  DeleteAdminKnowledgeIdData,
  DeleteAdminSettingsByKeyKeyData,
  DeleteAdminSettingsByKeyKeyResponse,
  GetAdminAuditAuthEventsData,
  GetAdminAuditLogsData,
  GetAdminAuditLogsCsvData,
  GetAdminChangeSetsData,
  GetAdminChangeSetsIdData,
  GetAdminFallbackData,
  GetAdminKnowledgeData,
  GetAdminIncidentsCandidatesData,
  GetAdminIndexHealthData,
  GetAdminMigrationSqlData,
  GetAdminNotificationsMattermostData,
  GetAdminOpsHomeData,
  GetAdminOpsPreflightData,
  GetAdminOpsWorkersData,
  GetAdminRetentionData,
  GetAdminRolesData,
  GetAdminSettingsEffectiveData,
  GetAdminSettingsEffectiveResponse,
  GetAdminSettingsExportData,
  GetAdminSettingsHistoryData,
  DeleteAdminTrackingViolationsData,
  GetAdminSsoKeycloakConfigData,
  GetAdminMcpOauthData,
  GetAdminTrackingViolationsData,
  PostAdminTrackingViolationsAllowData,
  GetAdminSystemErrorsData,
  PatchAdminKnowledgeIdData,
  PostAdminChangeImpactSimulateData,
  PostAdminChangeSetsData,
  PostAdminChangeSetsIdApplyData,
  PostAdminChangeSetsIdApproveData,
  PostAdminChangeSetsIdDryrunData,
  PostAdminChangeSetsIdRollbackData,
  PostAdminChangeSetsIdSubmitData,
  PostAdminFallbackData,
  PostAdminKnowledgeData,
  PostAdminNotificationsMattermostData,
  PostAdminNotificationsMattermostTestData,
  PostAdminRetentionData,
  PostAdminSecretsRotateData,
  PostAdminSettingsRollbackData,
  PostAdminSettingsTestClickhouseData,
  PostAdminSettingsTestText2SqlExecData,
  PostAdminSettingsTestText2SqlTwinData,
  PostAdminSsoKeycloakTestData,
  PostAdminSystemErrorsClearData,
  PutAdminSettingsBulkData,
  PutAdminSettingsBulkResponse,
  PutAdminSettingsByKeyKeyData,
  PutAdminSettingsByKeyKeyResponse,
  PutAdminSsoKeycloakConfigData,
} from "@/shared/api/generated";
import { operation, type WithBody, type WithQuery } from "@/shared/api/endpoint-factory";
import {
  auditLogListSchema,
  auditCsvSchema,
  auditCsvQuerySchema,
  authEventListSchema,
  changeImpactSchema,
  changeSetApplySchema,
  changeSetDryRunSchema,
  changeSetListSchema,
  changeSetSchema,
  connectionTestSchema,
  effectiveSettingsSchema,
  emptyBodySchema,
  fallbackReplaySchema,
  fallbackStatsSchema,
  incidentCandidatesSchema,
  indexHealthSchema,
  keycloakConfigSchema,
  keycloakTestSchema,
  mcpOAuthStatusSchema,
  trackingStatusSchema,
  knowledgeListSchema,
  knowledgeSavedSchema,
  migrationSqlSchema,
  notificationConfigSchema,
  notificationTestSchema,
  opsHomeSchema,
  opsPreflightSchema,
  opsWorkersSchema,
  recentLimitQuerySchema,
  retentionStatusSchema,
  roleCatalogSchema,
  settingExportSchema,
  settingHistoryQuerySchema,
  settingHistorySchema,
  settingRevertQuerySchema,
  settingViewSchema,
  settingsBatchSchema,
  systemAcknowledgementSchema,
  systemErrorListSchema,
  systemErrorQuerySchema,
  secretRotationResultSchema,
} from "@/shared/api/domains/system.schemas";

export interface SettingWriteBody {
  value: string;
  reason?: string;
  expected_version?: number;
}

export interface SettingRollbackBody {
  key: string;
  reason?: string;
  expected_version?: number;
  expected_updated_at?: string;
  expected_history_id?: string;
  expected_history_count?: number;
}

export interface ChangeSetCreateBody {
  title: string;
  description?: string;
  canary_scope?: string;
  items: ReadonlyArray<{ kind: string; key: string; value: string; note?: string }>;
}

export interface ChangeImpactBody {
  change_type: string;
  days: number;
  params: Record<string, string | number>;
}

export interface KnowledgeCreateBody {
  id?: string;
  name: string;
  content: string;
}

export interface KnowledgeUpdateBody {
  content?: string;
  enabled?: boolean;
  name?: string;
}

export interface KeycloakConfigBody {
  enabled: boolean;
  issuer_url: string;
  client_id: string;
  redirect_uri: string;
  scopes: readonly string[];
  default_role: string;
  role_claim: string;
  group_claim: string;
  allow_local_login: boolean;
  /** Silent (prompt=none) sign-in from the console when a Keycloak session exists. */
  auto_login: boolean;
  /** Omitted keeps the stored secret; "" clears it. Never read back from the server. */
  client_secret?: string;
  role_map?: Record<string, string>;
  expected_version?: number;
  /** Claim (or dotted path) whose department overrides the user's team; "" disables it. Omitted keeps the stored value. */
  department_claim?: string;
  /** Create a team for a department that matches none. Omitted keeps the stored value. */
  department_create_teams?: boolean;
  /** Use the Keycloak email even when email_verified is not true. Omitted keeps the stored value. */
  trust_email?: boolean;
}

export interface NotificationConfigBody {
  enabled?: boolean;
  webhook_url?: string;
  channel?: string;
  events?: readonly string[];
}

export const systemEndpoints = {
  secrets: {
    rotate: operation<WithBody<PostAdminSecretsRotateData, { new_secret: string }>, unknown>()(
      "POST",
      "/admin/secrets/rotate",
      secretRotationResultSchema,
    ),
  },
  settings: {
    effective: operation<GetAdminSettingsEffectiveData, GetAdminSettingsEffectiveResponse>()(
      "GET",
      "/admin/settings/effective",
      effectiveSettingsSchema,
    ),
    update: operation<
      WithBody<PutAdminSettingsByKeyKeyData, SettingWriteBody>,
      PutAdminSettingsByKeyKeyResponse
    >()("PUT", "/admin/settings/by-key/{key}", settingViewSchema),
    bulk: operation<PutAdminSettingsBulkData, PutAdminSettingsBulkResponse>()(
      "PUT",
      "/admin/settings/bulk",
      settingsBatchSchema,
    ),
    revert: operation<DeleteAdminSettingsByKeyKeyData, DeleteAdminSettingsByKeyKeyResponse>()(
      "DELETE",
      "/admin/settings/by-key/{key}",
      settingViewSchema,
      settingRevertQuerySchema,
    ),
    rollback: operation<WithBody<PostAdminSettingsRollbackData, SettingRollbackBody>, unknown>()(
      "POST",
      "/admin/settings/rollback",
      settingViewSchema,
    ),
    history: operation<WithQuery<GetAdminSettingsHistoryData, { key?: string; limit?: number }>, unknown>()(
      "GET",
      "/admin/settings/history",
      settingHistorySchema,
      settingHistoryQuerySchema,
    ),
    export: operation<GetAdminSettingsExportData, unknown>()(
      "GET",
      "/admin/settings/export",
      settingExportSchema,
    ),
    testClickhouse: operation<PostAdminSettingsTestClickhouseData, unknown>()(
      "POST",
      "/admin/settings/test/clickhouse",
      connectionTestSchema,
    ),
    testText2sqlExec: operation<PostAdminSettingsTestText2SqlExecData, unknown>()(
      "POST",
      "/admin/settings/test/text2sql-exec",
      connectionTestSchema,
    ),
    testText2sqlTwin: operation<PostAdminSettingsTestText2SqlTwinData, unknown>()(
      "POST",
      "/admin/settings/test/text2sql-twin",
      connectionTestSchema,
    ),
  },
  changeSets: {
    list: operation<GetAdminChangeSetsData, unknown>()("GET", "/admin/change-sets", changeSetListSchema),
    create: operation<WithBody<PostAdminChangeSetsData, ChangeSetCreateBody>, unknown>()(
      "POST",
      "/admin/change-sets",
      changeSetSchema,
    ),
    detail: operation<GetAdminChangeSetsIdData, unknown>()("GET", "/admin/change-sets/{id}", changeSetSchema),
    // The server accepts an optional body; this UI always supplies the generated note contract.
    remove: operation<
      WithBody<DeleteAdminChangeSetsIdData, NonNullable<DeleteAdminChangeSetsIdData["body"]>>,
      unknown
    >()("DELETE", "/admin/change-sets/{id}", systemAcknowledgementSchema),
    dryRun: operation<PostAdminChangeSetsIdDryrunData, unknown>()(
      "POST",
      "/admin/change-sets/{id}/dryrun",
      changeSetDryRunSchema,
    ),
    submit: operation<
      WithBody<PostAdminChangeSetsIdSubmitData, NonNullable<PostAdminChangeSetsIdSubmitData["body"]>>,
      unknown
    >()("POST", "/admin/change-sets/{id}/submit", changeSetSchema),
    approve: operation<
      WithBody<PostAdminChangeSetsIdApproveData, NonNullable<PostAdminChangeSetsIdApproveData["body"]>>,
      unknown
    >()("POST", "/admin/change-sets/{id}/approve", changeSetSchema),
    apply: operation<
      WithBody<PostAdminChangeSetsIdApplyData, NonNullable<PostAdminChangeSetsIdApplyData["body"]>>,
      unknown
    >()("POST", "/admin/change-sets/{id}/apply", changeSetApplySchema),
    rollback: operation<
      WithBody<PostAdminChangeSetsIdRollbackData, NonNullable<PostAdminChangeSetsIdRollbackData["body"]>>,
      unknown
    >()("POST", "/admin/change-sets/{id}/rollback", changeSetApplySchema),
    simulateImpact: operation<WithBody<PostAdminChangeImpactSimulateData, ChangeImpactBody>, unknown>()(
      "POST",
      "/admin/change-impact/simulate",
      changeImpactSchema,
    ),
  },
  systemErrors: {
    list: operation<WithQuery<GetAdminSystemErrorsData, { limit?: number }>, unknown>()(
      "GET",
      "/admin/system-errors",
      systemErrorListSchema,
      systemErrorQuerySchema,
    ),
    clear: operation<PostAdminSystemErrorsClearData, unknown>()(
      "POST",
      "/admin/system-errors/clear",
      systemAcknowledgementSchema,
    ),
  },
  sso: {
    config: operation<GetAdminSsoKeycloakConfigData, unknown>()(
      "GET",
      "/admin/sso/keycloak/config",
      keycloakConfigSchema,
    ),
    save: operation<WithBody<PutAdminSsoKeycloakConfigData, KeycloakConfigBody>, unknown>()(
      "PUT",
      "/admin/sso/keycloak/config",
      emptyBodySchema,
    ),
    test: operation<PostAdminSsoKeycloakTestData, unknown>()(
      "POST",
      "/admin/sso/keycloak/test",
      keycloakTestSchema,
    ),
  },
  // MCP over SSO: the switch, resource identifier, audiences and scopes are
  // ordinary settings under the "mcp" category; this call reports whether
  // Keycloak access tokens are actually accepted on /mcp and the values a
  // person copies into Keycloak or an MCP client.
  mcpOAuth: {
    status: operation<GetAdminMcpOauthData, unknown>()("GET", "/admin/mcp/oauth", mcpOAuthStatusSchema),
  },
  // Visitor tracking: the snippet itself is configured through the ordinary
  // settings under the "tracking" category; these calls surface what the
  // browser's content security policy refused and let the operator allow it.
  tracking: {
    status: operation<GetAdminTrackingViolationsData, unknown>()(
      "GET",
      "/admin/tracking/violations",
      trackingStatusSchema,
    ),
    clear: operation<DeleteAdminTrackingViolationsData, unknown>()(
      "DELETE",
      "/admin/tracking/violations",
      trackingStatusSchema,
    ),
    allow: operation<PostAdminTrackingViolationsAllowData, unknown>()(
      "POST",
      "/admin/tracking/violations/allow",
      trackingStatusSchema,
    ),
  },
  // The operations home the legacy console showed under #/ops-home. Every call here is
  // read-only: index health and migration SQL display DDL for an operator to review, and
  // the gateway never runs it.
  ops: {
    home: operation<GetAdminOpsHomeData, unknown>()("GET", "/admin/ops/home", opsHomeSchema),
    incidents: operation<GetAdminIncidentsCandidatesData, unknown>()(
      "GET",
      "/admin/incidents/candidates",
      incidentCandidatesSchema,
    ),
    workers: operation<GetAdminOpsWorkersData, unknown>()("GET", "/admin/ops/workers", opsWorkersSchema),
    preflight: operation<GetAdminOpsPreflightData, unknown>()(
      "GET",
      "/admin/ops/preflight",
      opsPreflightSchema,
    ),
    indexHealth: operation<GetAdminIndexHealthData, unknown>()(
      "GET",
      "/admin/index-health",
      indexHealthSchema,
    ),
    migrationSql: operation<GetAdminMigrationSqlData, unknown>()(
      "GET",
      "/admin/migration-sql",
      migrationSqlSchema,
    ),
  },
  // The knowledge cache the legacy console kept inside its settings tab: rules and
  // system prompts registered once and expanded upstream from a {{kb:ID}} reference.
  knowledge: {
    list: operation<GetAdminKnowledgeData, unknown>()("GET", "/admin/knowledge", knowledgeListSchema),
    create: operation<WithBody<PostAdminKnowledgeData, KnowledgeCreateBody>, unknown>()(
      "POST",
      "/admin/knowledge",
      knowledgeSavedSchema,
    ),
    update: operation<WithBody<PatchAdminKnowledgeIdData, KnowledgeUpdateBody>, unknown>()(
      "PATCH",
      "/admin/knowledge/{id}",
      knowledgeSavedSchema,
    ),
    remove: operation<DeleteAdminKnowledgeIdData, unknown>()(
      "DELETE",
      "/admin/knowledge/{id}",
      knowledgeSavedSchema,
    ),
  },
  roles: operation<GetAdminRolesData, unknown>()("GET", "/admin/roles", roleCatalogSchema),
  audit: {
    csv: operation<GetAdminAuditLogsCsvData, string>()(
      "GET",
      "/admin/audit-logs.csv",
      auditCsvSchema,
      auditCsvQuerySchema,
    ),
    logs: operation<WithQuery<GetAdminAuditLogsData, { limit?: number }>, unknown>()(
      "GET",
      "/admin/audit-logs",
      auditLogListSchema,
      recentLimitQuerySchema,
    ),
    authEvents: operation<WithQuery<GetAdminAuditAuthEventsData, { limit?: number }>, unknown>()(
      "GET",
      "/admin/audit/auth-events",
      authEventListSchema,
      recentLimitQuerySchema,
    ),
  },
  retention: {
    status: operation<GetAdminRetentionData, unknown>()("GET", "/admin/retention", retentionStatusSchema),
    run: operation<PostAdminRetentionData, unknown>()("POST", "/admin/retention", retentionStatusSchema),
  },
  fallback: {
    status: operation<GetAdminFallbackData, unknown>()("GET", "/admin/fallback", fallbackStatsSchema),
    replay: operation<PostAdminFallbackData, unknown>()("POST", "/admin/fallback", fallbackReplaySchema),
  },
  notifications: {
    config: operation<GetAdminNotificationsMattermostData, unknown>()(
      "GET",
      "/admin/notifications/mattermost",
      notificationConfigSchema,
    ),
    save: operation<WithBody<PostAdminNotificationsMattermostData, NotificationConfigBody>, unknown>()(
      "POST",
      "/admin/notifications/mattermost",
      notificationConfigSchema,
    ),
    test: operation<PostAdminNotificationsMattermostTestData, unknown>()(
      "POST",
      "/admin/notifications/mattermost/test",
      notificationTestSchema,
    ),
  },
} as const;
