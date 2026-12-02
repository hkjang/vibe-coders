import { defineFeatureModules } from "@/features/feature-module";

// Screens of the user console (docs/USER_CONSOLE_DESIGN.md section 2), plus the
// administrator screen that manages its notices, feedback and inquiries
// (`system.support`). Each screen owns one page file and one entry here.
export const consoleFeatureModules = defineFeatureModules([
  {
    featureId: "my.dashboard",
    load: () => import("@/features/console/dashboard/DashboardPage").then((module) => module.DashboardPage),
    queryKeys: [],
  },
  {
    featureId: "my.playground",
    load: () =>
      import("@/features/console/playground/PlaygroundPage").then((module) => module.PlaygroundPage),
    // Prompt text must never be a route parameter. The key selection travels as
    // `api_key_id`: the route guard strips a parameter named `key` as a credential.
    queryKeys: ["model", "key", "api_key_id"],
  },
  {
    featureId: "my.keys",
    load: () => import("@/features/console/keys/KeysPage").then((module) => module.KeysPage),
    // The key secret must never be a route parameter. `connection_client` is the
    // tool picked in the reused key panel's connection helper.
    queryKeys: ["connection_client"],
  },
  {
    featureId: "my.usage",
    load: () => import("@/features/console/usage/UsagePage").then((module) => module.UsagePage),
    // The route guard rejects any parameter named `key` as a credential; the key
    // filter is the identifier `api_key_id`, as on the request screens.
    queryKeys: ["days", "model", "api_key_id"],
  },
  {
    featureId: "my.cost",
    load: () => import("@/features/console/cost/CostPage").then((module) => module.CostPage),
    queryKeys: ["days", "model", "api_key_id"],
  },
  {
    featureId: "my.capacity",
    load: () => import("@/features/console/capacity/CapacityPage").then((module) => module.CapacityPage),
    queryKeys: ["hours"],
  },
  {
    featureId: "my.logs",
    load: () => import("@/features/console/logs/LogsPage").then((module) => module.LogsPage),
    queryKeys: ["from", "to", "model", "status", "api_key_id", "q", "cursor", "receipt"],
  },
  {
    featureId: "my.spend_limits",
    load: () => import("@/features/console/limits/LimitsPage").then((module) => module.LimitsPage),
    queryKeys: [],
  },
  {
    featureId: "my.rate_limits",
    load: () =>
      import("@/features/console/rate-limits/RateLimitsPage").then((module) => module.RateLimitsPage),
    queryKeys: [],
  },
  {
    featureId: "my.notices",
    load: () => import("@/features/console/notices/NoticesPage").then((module) => module.NoticesPage),
    queryKeys: ["notice"],
  },
  {
    featureId: "my.feedback",
    load: () => import("@/features/console/feedback/FeedbackPage").then((module) => module.FeedbackPage),
    queryKeys: ["tab", "page"],
  },
  {
    featureId: "my.contact",
    load: () => import("@/features/console/contact/ContactPage").then((module) => module.ContactPage),
    queryKeys: ["tab", "page"],
  },
  {
    featureId: "my.docs",
    load: () => import("@/features/console/docs/DocsPage").then((module) => module.DocsPage),
    queryKeys: [],
  },
  {
    featureId: "system.support",
    load: () =>
      import("@/features/console/support-admin/SupportAdminPage").then((module) => module.SupportAdminPage),
    queryKeys: ["tab", "kind", "status", "q", "page", "item"],
  },
]);
