import type { SrCheckBody, SrCheckResult } from "@/shared/api/domains/itsm-sr.schemas";
import { useMutationFeedback } from "@/shared/hooks/use-mutation-feedback";

import { srErrorMessage } from "./sr-errors";

const checkFailed = "SR을 확인하지 못했습니다.";

/**
 * The "SR 확인" button of an issue form: asks the server what issuing with the SR would do.
 * It issues nothing. A result belongs to the input it was asked for: `view` shows it only
 * while the form still holds the same SR (and whatever else `matches` compares).
 */
export function useSrCheck<Body extends SrCheckBody>(
  mutate: (body: Body) => Promise<SrCheckResult>,
  ownsResult?: (body: Body) => boolean,
) {
  const mutation = useMutationFeedback({
    observation: "test",
    ownsResult,
    mutate,
    errorMessage: checkFailed,
    errorFormatter: srErrorMessage,
  });
  const view = (matches: (body: Body) => boolean) => {
    const current = mutation.variables !== undefined && matches(mutation.variables);
    return {
      pending: mutation.isPending,
      result: current && mutation.isSuccess ? mutation.data : undefined,
      error: current && mutation.isError ? srErrorMessage(mutation.error, checkFailed) : undefined,
    };
  };
  return {
    view,
    run: (body: Body): void => {
      void mutation.mutateAsync(body).catch(() => undefined);
    },
    reset: mutation.reset,
  };
}
