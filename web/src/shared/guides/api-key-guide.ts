/**
 * The beginner's guide to issuing an API key, a static file of this build
 * (web/public/guides → dist/guides). The Go server serves every /app/* file without
 * authentication, so the login screen can link it. `/app/` is Vite's `base` and the
 * router's basename.
 */
export const apiKeyGuideUrl = "/app/guides/api-key-issuance-guide.pdf";
/** The name a download is saved under. */
export const apiKeyGuideFileName = "API-키-발급-가이드.pdf";
