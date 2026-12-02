import { useLocation } from "react-router";

/** Test-only: writes the current address where `currentAddress()` reads it. */
export function ConsoleLocationProbe(): React.JSX.Element {
  const location = useLocation();
  return <output data-testid="location" hidden>{`${location.pathname}${location.search}`}</output>;
}
