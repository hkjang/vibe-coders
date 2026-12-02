import { useMeOnboardingPackQuery } from "@/features/access/me/use-me-queries";

export interface GatewayAddress {
  /** `https://host/v1`, as the server advertises it. Empty until known. */
  baseUrl: string;
  /** Scheme and host of the gateway, for `/swagger` style links. */
  origin: string;
  /** True when `baseUrl` came from the server rather than from this page's address. */
  confirmed: boolean;
  /** A model to put in examples: the first recommended or available one. */
  exampleModel: string;
  isPending: boolean;
  isError: boolean;
  retry: () => void;
}

const fallbackModel = "vibe/auto";

/**
 * Address of this gateway for examples, from the existing onboarding-pack query.
 * Must render inside `ConsoleReadBoundary`. When the server cannot say, examples fall
 * back to the address the console itself was opened at, and say so.
 */
export function useGatewayAddress(): GatewayAddress {
  const pack = useMeOnboardingPackQuery("openai-sdk", true);
  const confirmed = Boolean(pack.data?.base_url);
  const baseUrl = pack.data?.base_url || `${window.location.origin}/v1`;
  let origin = window.location.origin;
  try {
    origin = new URL(baseUrl).origin;
  } catch {
    // The onboarding reader already validated the URL; keep the page origin otherwise.
  }
  return {
    baseUrl,
    origin,
    confirmed,
    exampleModel: pack.data?.recommended_models[0] || pack.data?.available_models[0] || fallbackModel,
    isPending: pack.isPending,
    isError: pack.isError,
    retry: () => void pack.refetch(),
  };
}
