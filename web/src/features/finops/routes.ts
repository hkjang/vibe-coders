import { defineFeatureModules } from "@/features/feature-module";

// Screens owned by the finops domain. Register each implemented feature here.
export const finopsFeatureModules = defineFeatureModules([
  {
    featureId: "finops.overview",
    load: () => import("./overview/FinopsPage").then((module) => module.FinopsPage),
    queryKeys: ["dimension", "month", "tab", "window"],
  },
  {
    featureId: "finops.limits",
    load: () => import("./limits/LimitsAdminPage").then((module) => module.LimitsAdminPage),
    // `item` opens a user's or key's detail sheet; `user` narrows the key list to one owner.
    queryKeys: ["tab", "q", "team", "sort", "page", "item", "user"],
  },
]);
