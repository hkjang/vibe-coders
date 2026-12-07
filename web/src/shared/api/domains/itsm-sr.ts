import { operation, type WithBody } from "@/shared/api/endpoint-factory";
import type {
  GetAdminItsmSrConfigData,
  PostAdminItsmSrTestData,
  PutAdminItsmSrConfigData,
} from "@/shared/api/generated";

import {
  itsmSrConfigResponseSchema,
  itsmSrTestResultSchema,
  type ItsmSrConfigSaveBody,
  type ItsmSrTestBody,
} from "./itsm-sr.schemas";

// The ITSM SR settings (docs/ADMIN_GUIDE.md "ITSM SR 연동"). Reading needs admin:read;
// saving and testing need admin:write. The stored authentication key never leaves the server.
export const itsmSrEndpoints = {
  config: operation<GetAdminItsmSrConfigData, unknown>()(
    "GET",
    "/admin/itsm-sr/config",
    itsmSrConfigResponseSchema,
  ),
  save: operation<WithBody<PutAdminItsmSrConfigData, ItsmSrConfigSaveBody>, unknown>()(
    "PUT",
    "/admin/itsm-sr/config",
    itsmSrConfigResponseSchema,
  ),
  test: operation<WithBody<PostAdminItsmSrTestData, ItsmSrTestBody>, unknown>()(
    "POST",
    "/admin/itsm-sr/test",
    itsmSrTestResultSchema,
  ),
} as const;
