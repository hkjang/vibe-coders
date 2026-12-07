import { useAuth } from "@/app/auth/AuthProvider";
import { containsPotentialSecret } from "@/shared/security/secrets";

/** A value from the ITSM as shown, unless it looks like a credential. */
export function useSrSafeText(): (value: string) => string {
  const { credentialPrefixes } = useAuth();
  return (value) => (containsPotentialSecret(value, credentialPrefixes) ? "보호된 값" : value);
}
