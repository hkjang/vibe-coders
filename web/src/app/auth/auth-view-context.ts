import { createContext } from "react";

import type { AuthContextValue } from "./AuthProvider";

/**
 * A narrowed authority for the screens below it, read by `useAuth` in place of the
 * signed-in one. Only the administrator's user mode sets it: it narrows the view and
 * never adds to it, and the token and API client stay the signed-in account's.
 */
export const AuthViewContext = createContext<AuthContextValue | undefined>(undefined);
