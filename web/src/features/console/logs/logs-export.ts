import { apiClient } from "@/shared/api/client";
import type { ConsoleLogsExportQuery } from "@/shared/api/domains/console-usage";
import { downloadApiFile } from "@/shared/api/download-file";
import { fileEndpoints } from "@/shared/api/file-endpoints";
import type { FileDownloadContext } from "@/shared/hooks/use-file-download";

/** Downloads the caller's own request log as CSV, with the filter of the list. */
export async function downloadConsoleLogsCsv(
  query: ConsoleLogsExportQuery,
  ownership: FileDownloadContext,
): Promise<void> {
  const file = await apiClient.file(fileEndpoints.consoleLogs, {
    ...ownership,
    query,
    routeId: "my.logs",
  });
  downloadApiFile("my-requests.csv", file);
}
